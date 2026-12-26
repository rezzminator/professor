package run

import (
	"context"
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

// A headless run sets its own config dir and keeps the parent's identity, pane and credentials out.
func TestSetEnvironmentByEngine(t *testing.T) {
	hygiene := []string{
		"ENABLE_PROMPT_CACHING_1H=1", "ANTHROPIC_API_KEY=key", "CLAUDE_CODE_SESSION_ID=parent",
		"CLAUDE_PROJECT_DIR=/parent", "TMUX=parent", "TMUX_PANE=parent",
		"OPENAI_API_KEY=openai", "OPENAI_BASE_URL=https://endpoint",
	}
	credentials := []string{
		"ENABLE_PROMPT_CACHING_1H",
		"ANTHROPIC_API_KEY",
		"CLAUDE_PROJECT_DIR",
		"OPENAI_API_KEY",
		"OPENAI_BASE_URL",
	}
	identity := []string{"CLAUDE_CODE_SESSION_ID", "TMUX", "TMUX_PANE"}
	// the login default's sentinel must not make the child read pfm's choice as the login default
	sentinel := []string{"CLAUDE_CONFIG_DIR=/home/test/.cc/1", claudelaunch.ConfigDirDefaultEnv + "=/home/test/.cc/1"}
	// only the interactive chat bound to a Herdr pane reports to it
	herdr := []string{
		"HERDR_ENV=1", "HERDR_PANE_ID=w1:p2", "HERDR_SOCKET_PATH=/run/herdr.sock", "HERDR_BIN_PATH=/usr/bin/herdr",
		"PATH=/usr/bin",
	}
	herdrNames := []string{"HERDR_ENV", "HERDR_PANE_ID", "HERDR_SOCKET_PATH", "HERDR_BIN_PATH"}
	type row struct {
		name      string
		engine    pfmengine.ID
		explicit  bool
		configDir string
		env       []string
		gone      []string
		kept      []string
	}
	rows := []row{
		{"inherited hygiene", pfmengine.Claude, false, "/cfg", hygiene, append(credentials, identity...), nil},
		{"explicit hygiene", pfmengine.Claude, true, "/cfg", hygiene, identity, []string{
			"ENABLE_PROMPT_CACHING_1H=1", "ANTHROPIC_API_KEY=key", "CLAUDE_PROJECT_DIR=/parent",
			"OPENAI_API_KEY=openai", "OPENAI_BASE_URL=https://endpoint",
		}},
		{
			"no descriptor launch env",
			pfmengine.Claude,
			false,
			"/cfg",
			[]string{"PATH=/usr/bin"},
			[]string{"CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION"},
			nil,
		},
		{
			"codex keeps project dir",
			pfmengine.Codex,
			false,
			"",
			[]string{"CLAUDE_PROJECT_DIR=/parent"},
			nil,
			[]string{"CLAUDE_PROJECT_DIR=/parent"},
		},
		{
			"opencode keeps project dir",
			pfmengine.OpenCode,
			false,
			"",
			[]string{"CLAUDE_PROJECT_DIR=/parent"},
			nil,
			[]string{"CLAUDE_PROJECT_DIR=/parent"},
		},
	}
	for _, explicit := range []bool{false, true} {
		rows = append(
			rows,
			row{
				"sentinel",
				pfmengine.Claude,
				explicit,
				"/cfg2",
				sentinel,
				[]string{claudelaunch.ConfigDirDefaultEnv},
				[]string{"CLAUDE_CONFIG_DIR=/cfg2"},
			},
		)
		for _, engine := range []pfmengine.ID{pfmengine.Claude, pfmengine.Codex, pfmengine.OpenCode} {
			rows = append(
				rows,
				row{"herdr " + string(engine), engine, explicit, "", herdr, herdrNames, []string{"PATH=/usr/bin"}},
			)
		}
	}
	for _, row := range rows {
		var got []string
		setEnvironment(row.env, row.engine, row.configDir, row.explicit, &got)
		for _, name := range row.gone {
			if value := lastEnvironmentValue(got, name); value != "" {
				t.Errorf("%s explicit=%t: %s leaked as %q", row.name, row.explicit, name, value)
			}
		}
		for _, entry := range row.kept {
			name, want, _ := strings.Cut(entry, "=")
			if value := lastEnvironmentValue(got, name); value != want {
				t.Errorf("%s explicit=%t: %s = %q, want %q in %q", row.name, row.explicit, name, value, want, got)
			}
		}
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
	equal(t, "environment", strings.Join(got, "\n"), "CLAUDE_CONFIG_DIR=/cfg")
}

func TestClaudeResolveDoesNotUseAskModelOrEffort(t *testing.T) {
	machine := claudeMachine(engineBinary(t), t.TempDir())
	machine.Ask.Prefs = map[pfmengine.ID]pfmconfig.EnginePrefs{pfmengine.Claude: {Model: "ask-model", Effort: "high"}}
	request, err := Resolve(Request{Config: machine, Engine: pfmengine.Claude})
	must(t, err)
	equal(t, "model/effort from the ask block", request.Model+"/"+request.Effort, "/")
	_, err = Resolve(Request{Config: machine, Engine: pfmengine.Claude, Account: 99})
	equal(t, "unknown account", errText(err), "requested Claude account 99 is not in the configured roster")
}

func TestResolveChecksOnlyClaudeConfigDir(t *testing.T) {
	for _, engine := range []pfmengine.ID{pfmengine.Claude, pfmengine.Codex, pfmengine.OpenCode} {
		for _, withoutAccount := range []bool{false, true} {
			t.Run(
				string(engine)+map[bool]string{false: "/roster", true: "/without-account"}[withoutAccount],
				func(t *testing.T) {
					binary := engineBinary(t)
					dir := filepath.Join(t.TempDir(), string(engine))
					if engine == pfmengine.OpenCode {
						dir = filepath.Join(filepath.Dir(dir), "opencode")
					}
					request := Request{
						Engine:         engine,
						Native:         true,
						Model:          "test-model",
						WithoutAccount: withoutAccount,
						Config: pfmconfig.Config{
							Claude:   pfmconfig.ClaudePrefs{Binary: binary},
							Codex:    pfmconfig.CodexPrefs{Binary: binary},
							OpenCode: pfmconfig.OpenCodePrefs{Binary: binary},
						},
					}
					switch {
					case !withoutAccount:
						request.Config.Accounts = []pfmconfig.Account{{ID: 1, ConfigDir: dir}}
						request.Config.CodexAccounts = []pfmconfig.CodexAccount{{ID: 1, Home: dir}}
						request.Config.OpenCodeAccounts = []pfmconfig.OpenCodeAccount{{ID: 1, Home: dir}}
					case engine == pfmengine.OpenCode:
						request.Env = []string{"XDG_DATA_HOME=" + filepath.Dir(dir)}
					default:
						request.Env = []string{pfmengine.MustLookup(engine).HomeEnv + "=" + dir}
					}
					resolved, err := Resolve(request)
					if engine == pfmengine.Claude {
						want := dir + " does not exist — run pfm install"
						if !withoutAccount {
							want = "account 1: " + want
						}
						equal(t, "Resolve error", errText(err), want)
						return
					}
					must(t, err)
					equal(t, "ConfigDir", resolved.ConfigDir, dir)
				},
			)
		}
	}
}

// No Claude account's claude.settings overlay variable is a Codex or OpenCode run's own, inherited
// or under --env; the user's own and the ones --env names stay, a Claude run's environment stays whole.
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
			var machine pfmconfig.Config
			if engine == pfmengine.Codex {
				machine = machineFor(t, engine)
			} else {
				machine = opencodeMachine(engineBinary(t), opencodeHome(t))
				machine.OpenCodeAccounts[0].ID = 1
			}
			machine.Accounts = accounts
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
			equal(t, "child PFM_T_ entries", ours(starts[0].Opts.Env), []string{"PFM_T_OWN=mine"})
		})
	}
	environ := []string{"PFM_T_OVERLAY=theirs", "PFM_T_OWN=mine"}
	for _, row := range []struct {
		engine  pfmengine.ID
		entries []string
		want    []string
	}{
		{pfmengine.Codex, []string{"PFM_T_ADDED=1"}, []string{"PFM_T_ADDED=1", "PFM_T_OWN=mine"}},
		{pfmengine.OpenCode, []string{"PFM_T_ADDED=1"}, []string{"PFM_T_ADDED=1", "PFM_T_OWN=mine"}},
		{pfmengine.OpenCode, []string{"PFM_T_OVERLAY=asked"}, []string{"PFM_T_OVERLAY=asked", "PFM_T_OWN=mine"}},
		{pfmengine.Claude, []string{"PFM_T_OWN=new"}, []string{"PFM_T_OVERLAY=theirs", "PFM_T_OWN=new"}},
	} {
		got, err := EnvWith(
			environ,
			Request{Config: pfmconfig.Config{Accounts: accounts}, Engine: row.engine},
			row.entries,
		)
		must(t, err)
		equal(t, "EnvWith "+string(row.engine), ours(got), row.want)
	}
	for _, entry := range []string{"", "PFM_T_BARE", "=1", "PFM_T_NUL=\x00"} {
		_, err := EnvWith(environ, Request{Engine: pfmengine.OpenCode}, []string{entry})
		equal(t, "EnvWith("+entry+")", errText(err), "--env requires KEY=VALUE")
	}
}
