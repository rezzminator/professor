package run

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestClaudeEnvironmentUsesRegistryHygiene(t *testing.T) {
	for _, test := range []struct {
		name     string
		explicit bool
		wantKey  bool
	}{
		{"inherited", false, false},
		{"explicit", true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var got []string
			setEnvironment([]string{
				"ENABLE_PROMPT_CACHING_1H=1", "ANTHROPIC_API_KEY=key", "CLAUDE_CODE_SESSION_ID=parent",
				"CLAUDE_PROJECT_DIR=/parent", "TMUX=parent", "TMUX_PANE=parent",
				"OPENAI_API_KEY=openai", "OPENAI_BASE_URL=https://endpoint",
			}, pfmengine.Claude, "/cfg", test.explicit, &got)
			for _, name := range []string{"CLAUDE_CODE_SESSION_ID", "TMUX", "TMUX_PANE"} {
				if lastEnvironmentValue(got, name) != "" {
					t.Fatalf("%s leaked: %q", name, got)
				}
			}
			for _, name := range []string{"ENABLE_PROMPT_CACHING_1H", "ANTHROPIC_API_KEY", "CLAUDE_PROJECT_DIR", "OPENAI_API_KEY", "OPENAI_BASE_URL"} {
				if (lastEnvironmentValue(got, name) != "") != test.wantKey {
					t.Fatalf("%s in %q, explicit=%t", name, got, test.explicit)
				}
			}
		})
	}
}

func TestClaudeEnvironmentDropsInheritedLaunchSettings(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no bash to resolve: the launch shell adds nothing in either test binary
	var got []string
	setEnvironment([]string{
		"CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH=9",
		"CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION=99",
		"CLAUDE_CODE_TMUX_TRUECOLOR=1",
	}, pfmengine.Claude, "/cfg", false, &got)
	if got, want := strings.Join(got, "\n"), "CLAUDE_CONFIG_DIR=/cfg"; got != want {
		t.Fatalf("environment = %q, want %q", got, want)
	}
}

func TestClaudeEnvironmentDoesNotAppendDescriptorLaunchEnv(t *testing.T) {
	var got []string
	setEnvironment([]string{"PATH=/usr/bin"}, pfmengine.Claude, "/cfg", false, &got)
	if lastEnvironmentValue(got, "CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION") != "" {
		t.Fatalf("descriptor launch environment leaked: %q", got)
	}
}

func TestOtherEngineEnvironmentKeepsClaudeProjectDir(t *testing.T) {
	for _, engine := range []pfmengine.ID{pfmengine.Codex, pfmengine.OpenCode} {
		var got []string
		setEnvironment([]string{"CLAUDE_PROJECT_DIR=/parent"}, engine, "", false, &got)
		if value := lastEnvironmentValue(got, "CLAUDE_PROJECT_DIR"); value != "/parent" {
			t.Fatalf("%s CLAUDE_PROJECT_DIR = %q, want /parent", engine, value)
		}
	}
}

func TestClaudeResolveDoesNotUseAskModelOrEffort(t *testing.T) {
	binary := engineBinary(t)
	machine := claudeMachine(binary, t.TempDir())
	machine.Ask.Prefs = map[pfmengine.ID]pfmconfig.EnginePrefs{
		pfmengine.Claude: {Model: "ask-model", Effort: "high"},
	}
	request, err := Resolve(Request{Config: machine, Engine: pfmengine.Claude})
	if err != nil {
		t.Fatal(err)
	}
	if request.Model != "" || request.Effort != "" {
		t.Fatalf("Claude resolved model=%q effort=%q from ask block", request.Model, request.Effort)
	}
}

func TestResolveUnknownClaudeAccountNamesRosterError(t *testing.T) {
	machine := claudeMachine(engineBinary(t), t.TempDir())
	_, err := Resolve(Request{Config: machine, Engine: pfmengine.Claude, Account: 99})
	if err == nil || err.Error() != "requested Claude account 99 is not in the configured roster" {
		t.Fatalf("Resolve unknown account error = %v", err)
	}
}

func TestResolveChecksOnlyClaudeConfigDir(t *testing.T) {
	for _, engine := range []pfmengine.ID{pfmengine.Claude, pfmengine.Codex, pfmengine.OpenCode} {
		for _, withoutAccount := range []bool{false, true} {
			name := string(engine) + "/roster"
			if withoutAccount {
				name = string(engine) + "/without-account"
			}
			t.Run(name, func(t *testing.T) {
				binary := engineBinary(t)
				dir := filepath.Join(t.TempDir(), string(engine))
				if engine == pfmengine.OpenCode {
					dir = filepath.Join(filepath.Dir(dir), "opencode")
				}
				machine := pfmconfig.Config{
					Claude:   pfmconfig.ClaudePrefs{Binary: binary},
					Codex:    pfmconfig.CodexPrefs{Binary: binary},
					OpenCode: pfmconfig.OpenCodePrefs{Binary: binary},
				}
				request := Request{Config: machine, Engine: engine, Native: true, Model: "test-model"}
				if withoutAccount {
					request.WithoutAccount = true
					name := pfmengine.MustLookup(engine).HomeEnv
					if engine == pfmengine.OpenCode {
						request.Env = []string{"XDG_DATA_HOME=" + filepath.Dir(dir)}
					} else {
						request.Env = []string{name + "=" + dir}
					}
				} else {
					request.Config.Accounts = []pfmconfig.Account{{ID: 1, ConfigDir: dir}}
					request.Config.CodexAccounts = []pfmconfig.CodexAccount{{ID: 1, Home: dir}}
					request.Config.OpenCodeAccounts = []pfmconfig.OpenCodeAccount{{ID: 1, Home: dir}}
				}
				resolved, err := Resolve(request)
				if engine == pfmengine.Claude {
					want := dir + " does not exist — run pfm install"
					if !withoutAccount {
						want = "account 1: " + want
					}
					if err == nil || err.Error() != want {
						t.Fatalf("Resolve error=%v, want %q", err, want)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if resolved.ConfigDir != dir {
					t.Fatalf("ConfigDir=%q, want %q", resolved.ConfigDir, dir)
				}
			})
		}
	}
}

// TestClaudeEnvironmentDropsTheLoginDefaultSentinel: a headless run sets its
// own CLAUDE_CONFIG_DIR, so the login default's sentinel must not ride along
// and make the child's readers take pfm's choice for the login default.
func TestClaudeEnvironmentDropsTheLoginDefaultSentinel(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		var got []string
		setEnvironment([]string{
			"CLAUDE_CONFIG_DIR=/home/test/.cc/1", claudelaunch.ConfigDirDefaultEnv + "=/home/test/.cc/1",
		}, pfmengine.Claude, "/cfg2", explicit, &got)
		if value := lastEnvironmentValue(got, claudelaunch.ConfigDirDefaultEnv); value != "" {
			t.Errorf("explicit=%t: sentinel survived as %q in %q", explicit, value, got)
		}
		if value := lastEnvironmentValue(got, "CLAUDE_CONFIG_DIR"); value != "/cfg2" {
			t.Errorf("explicit=%t: CLAUDE_CONFIG_DIR=%q, want /cfg2", explicit, value)
		}
	}
}

// Only the interactive chat bound to a Herdr pane reports to it: every
// headless or nested engine door drops the Herdr variables, whatever the
// engine and whether the caller supplied the environment.
func TestHeadlessEnvironmentDropsTheHerdrPaneForEveryEngine(t *testing.T) {
	inherited := []string{
		"HERDR_ENV=1", "HERDR_PANE_ID=w1:p2", "HERDR_SOCKET_PATH=/run/herdr.sock", "HERDR_BIN_PATH=/usr/bin/herdr",
		"PATH=/usr/bin",
	}
	for _, engine := range []pfmengine.ID{pfmengine.Claude, pfmengine.Codex, pfmengine.OpenCode} {
		for _, explicit := range []bool{false, true} {
			var got []string
			setEnvironment(inherited, engine, "", explicit, &got)
			for _, name := range []string{"HERDR_ENV", "HERDR_PANE_ID", "HERDR_SOCKET_PATH", "HERDR_BIN_PATH"} {
				if value := lastEnvironmentValue(got, name); value != "" {
					t.Errorf("%s explicit=%t: %s leaked as %q in %q", engine, explicit, name, value, got)
				}
			}
			if lastEnvironmentValue(got, "PATH") != "/usr/bin" {
				t.Errorf("%s explicit=%t: PATH lost in %q", engine, explicit, got)
			}
		}
	}
}

// TestHeadlessRunsDropClaudeOverlayVariables: no Claude account's claude.settings
// overlay variable is a Codex or OpenCode run's own, inherited or under --env;
// the user's own variables and the ones --env names stay, and a Claude run's
// explicit environment stays whole.
func TestHeadlessRunsDropClaudeOverlayVariables(t *testing.T) {
	t.Setenv("PFM_T_OVERLAY", "theirs")
	t.Setenv("PFM_T_OWN", "mine")
	ours := func(environment []string) []string {
		var found []string
		for _, entry := range environment {
			if strings.HasPrefix(entry, "PFM_T_") {
				found = append(found, entry)
			}
		}
		slices.Sort(found)
		return found
	}
	accounts := []pfmconfig.Account{{
		ID: 1, ConfigDir: t.TempDir(),
		Claude: &pfmconfig.ClaudePrefs{Settings: map[string]any{"env": map[string]any{"PFM_T_OVERLAY": "theirs"}}},
	}}
	for _, engine := range []pfmengine.ID{pfmengine.Codex, pfmengine.OpenCode} {
		t.Run(string(engine), func(t *testing.T) {
			binary := engineBinary(t)
			machine := pfmconfig.Config{Accounts: accounts}
			if engine == pfmengine.Codex {
				machine.Codex = pfmconfig.CodexPrefs{Binary: binary}
				codexHome := t.TempDir()
				login := []byte(`{"tokens":{"access_token":"fixture","account_id":"fixture"}}`)
				if err := os.WriteFile(filepath.Join(codexHome, "auth.json"), login, 0o600); err != nil {
					t.Fatal(err)
				}
				machine.CodexAccounts = []pfmconfig.CodexAccount{{ID: 1, Home: codexHome}}
			} else {
				machine.OpenCode = pfmconfig.OpenCodePrefs{Binary: binary}
				machine.OpenCodeAccounts = []pfmconfig.OpenCodeAccount{{ID: 1, Home: opencodeHome(t)}}
			}
			runner := fakeEngine(deps.StartOutput{})
			// The fake child answers nothing, so only what it was handed is judged.
			_, runErr := Run(context.Background(), Request{
				Config: machine, Engine: engine, Prompt: "x", TempDir: t.TempDir(),
				Runner: runner, Clock: clock.NewFake(time.Unix(0, 0)),
			})
			starts := runner.Starts()
			if len(starts) == 0 {
				t.Fatalf("no engine started: %v", runErr)
			}
			if got, want := ours(starts[0].Opts.Env), []string{"PFM_T_OWN=mine"}; !slices.Equal(got, want) {
				t.Errorf("child PFM_T_ entries = %q, want %q", got, want)
			}
		})
	}
	environ := []string{"PFM_T_OVERLAY=theirs", "PFM_T_OWN=mine"}
	for _, test := range []struct {
		engine  pfmengine.ID
		entries []string
		want    []string
	}{
		{pfmengine.Codex, []string{"PFM_T_ADDED=1"}, []string{"PFM_T_ADDED=1", "PFM_T_OWN=mine"}},
		{pfmengine.OpenCode, []string{"PFM_T_ADDED=1"}, []string{"PFM_T_ADDED=1", "PFM_T_OWN=mine"}},
		{pfmengine.OpenCode, []string{"PFM_T_OVERLAY=asked"}, []string{"PFM_T_OVERLAY=asked", "PFM_T_OWN=mine"}},
		{pfmengine.Claude, []string{"PFM_T_OWN=new"}, []string{"PFM_T_OVERLAY=theirs", "PFM_T_OWN=new"}},
	} {
		request := Request{Config: pfmconfig.Config{Accounts: accounts}, Engine: test.engine}
		got, err := EnvWith(environ, request, test.entries)
		if err != nil || !slices.Equal(ours(got), test.want) {
			t.Errorf("EnvWith(%s, %q) = %q, %v, want %q", test.engine, test.entries, got, err, test.want)
		}
	}
	for _, entry := range []string{"", "PFM_T_BARE", "=1", "PFM_T_NUL=\x00"} {
		if got, err := EnvWith(environ, Request{Engine: pfmengine.OpenCode}, []string{entry}); err == nil ||
			err.Error() != "--env requires KEY=VALUE" {
			t.Errorf("EnvWith(%q) = %q, %v, want a KEY=VALUE refusal", entry, got, err)
		}
	}
}
