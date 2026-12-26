package action

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestCodexArgsBuildsTheWordsInOrder(t *testing.T) {
	got, err := CodexArgs("gpt-test", t.TempDir(), "high", CodexInstructions("be brief"), CodexResume, "abc-123")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"--model", "gpt-test",
		"-c", `model_reasoning_effort="high"`,
		"-c", "developer_instructions=\"\"\"\nbe brief\"\"\"",
		"resume", "abc-123",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("argv = %q, want %q", got, want)
	}
}

func TestCodexArgsEmptyInputsGiveNoWordsAndResumeAloneIsLegal(t *testing.T) {
	got, err := CodexArgs("", "", "", nil, "", "")
	if err != nil || len(got) != 0 {
		t.Fatalf("empty = %q, %v", got, err)
	}
	got, err = CodexArgs("", "", "", nil, CodexResume, "abc")
	if err != nil || !reflect.DeepEqual(got, []string{"resume", "abc"}) {
		t.Fatalf("resume only = %q, %v", got, err)
	}
}

func TestCodexArgsBadVerbAndInstructionsPointer(t *testing.T) {
	for _, verb := range []string{"", "exec", "fork", "Resume"} {
		_, err := CodexArgs("", "", "", nil, verb, "thread-1")
		if err == nil || !strings.Contains(err.Error(), "is not resume") {
			t.Fatalf("verb %q err = %v", verb, err)
		}
	}
	empty := ""
	got, err := CodexArgs("", "", "", &empty, "", "")
	if err != nil || !reflect.DeepEqual(got, []string{"-c", "developer_instructions=\"\"\"\n\"\"\""}) {
		t.Fatalf("empty non-nil instructions = %q, %v", got, err)
	}
	if CodexInstructions("") != nil || *CodexInstructions("x") != "x" {
		t.Fatal("CodexInstructions: empty must be nil, text must round-trip")
	}
}

func TestCodexArgsRefusesAnUnsafeResumeID(t *testing.T) {
	for _, id := range []string{"a\nb", "a\rb", "a\x00b"} {
		_, err := CodexArgs("", "", "", nil, CodexResume, id)
		if err == nil || err.Error() != "codex resume requires one safe session id" {
			t.Fatalf("id %q err = %v", id, err)
		}
	}
}

// TestCodexAndOpenCodeLaunchesCarryThePluginLogDir: every Codex and OpenCode
// launch door carries PLUGIN_LOG_DIR as the Claude accounts' settings.json
// sets it, the launching environment's value winning, none when unconfigured.
func TestCodexAndOpenCodeLaunchesCarryThePluginLogDir(t *testing.T) {
	for _, test := range []struct {
		name, environ, settings string
		want                    []string
	}{
		{"configured", "", `{"env":{"PLUGIN_LOG_DIR":"/configured"}}`, []string{"PLUGIN_LOG_DIR=/configured"}},
		{
			"launching environment wins", "/explicit", `{"env":{"PLUGIN_LOG_DIR":"/configured"}}`,
			[]string{"PLUGIN_LOG_DIR=/explicit"},
		},
		{"unconfigured", "", `{"env":{"OTHER":"1"}}`, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv(claudelaunch.PluginLogDirEnv, test.environ)
			home := t.TempDir()
			machine := testMachineConfig(home)
			machine.OpenCodeAccounts = []pfmconfig.OpenCodeAccount{{ID: 1, Home: home + "/opencode"}}
			settings := filepath.Join(machine.Accounts[0].ConfigDir, "settings.json")
			if err := os.WriteFile(settings, []byte(test.settings), 0o600); err != nil {
				t.Fatal(err)
			}
			pluginLog := func(words []string) []string {
				var found []string
				for _, word := range words {
					if strings.HasPrefix(word, claudelaunch.PluginLogDirEnv+"=") {
						found = append(found, word)
					}
				}
				return found
			}
			check := func(door string, words []string, marker string, want []string) {
				t.Helper()
				if !slices.Contains(words, marker) {
					t.Fatalf("%s carries no %s, so it did not run: %q", door, marker, words)
				}
				if got := pluginLog(words); !slices.Equal(got, want) {
					t.Errorf("%s PLUGIN_LOG_DIR = %q, want %q (settings %s)", door, got, want, settings)
				}
			}
			var wantShell []string
			for _, assignment := range test.want {
				name, value, _ := strings.Cut(assignment, "=")
				wantShell = append(wantShell, name+"="+cmdparse.Quote(value))
			}
			codexHome := "CODEX_HOME=" + home + "/.codex"
			request := HeadlessRequest{
				Name:           "worker",
				CWD:            "/work/native",
				Home:           home,
				PrimaryAccount: 1,
				Config:         machine,
			}
			codex, err := PlanCodex(request)
			if err != nil {
				t.Fatal(err)
			}
			check("PlanCodex recipe", codex.SeatRun.Env, codexHome, test.want)
			check("PlanCodex shell", strings.Fields(codex.Run), "CODEX_HOME="+cmdparse.Quote(home+"/.codex"), wantShell)
			opencode, err := PlanOpenCode(request)
			if err != nil {
				t.Fatal(err)
			}
			check(
				"PlanOpenCode recipe",
				opencode.SeatRun.Env,
				`OPENCODE_CONFIG_CONTENT={"plugin":["file://`+paths.OpenCodeHerdrPlugin(home)+`"]}`,
				test.want,
			)
			if got := LaunchPluginLogEnv(machine, nil); !slices.Equal(got, test.want) {
				t.Errorf("LaunchPluginLogEnv = %q, want %q", got, test.want)
			}
			adopter := codexSeatRun(
				machine,
				1,
				map[string]string{claudelaunch.PluginLogDirEnv: "/adopter"},
				"/work/native",
			)
			check("adopter envs recipe", adopter.Env, codexHome, []string{"PLUGIN_LOG_DIR=/adopter"})
		})
	}
}

// overlayEnv is a Claude account whose claude.settings overlay sets names.
func overlayEnv(account pfmconfig.Account, names ...string) pfmconfig.Account {
	env := map[string]any{}
	for _, name := range names {
		env[name] = "theirs"
	}
	account.Claude = &pfmconfig.ClaudePrefs{Settings: map[string]any{"env": env}}
	return account
}

// TestCodexAndOpenCodeLaunchesDropEveryClaudeOverlayVariable: no Claude account's
// claude.settings overlay is a Codex or OpenCode chat's own, the first account's
// included, so every launch door drops them all and nothing else of the user's;
// an overlay's PLUGIN_LOG_DIR never rides in from the launching chat.
func TestCodexAndOpenCodeLaunchesDropEveryClaudeOverlayVariable(t *testing.T) {
	t.Setenv("PFM_T_FIRST", "theirs")
	t.Setenv("PFM_T_SECOND", "theirs")
	t.Setenv("PFM_T_OWN", "mine")
	t.Setenv(claudelaunch.PluginLogDirEnv, "/leaked")
	home := t.TempDir()
	machine := testMachineConfig(home)
	machine.OpenCodeAccounts = []pfmconfig.OpenCodeAccount{{ID: 1, Home: home + "/opencode"}}
	machine.Accounts[0] = overlayEnv(machine.Accounts[0], "PFM_T_FIRST")
	machine.Accounts[1] = overlayEnv(machine.Accounts[1], "PFM_T_SECOND", claudelaunch.PluginLogDirEnv)

	doors := map[string][]string{}
	recipe := func(door string, run *fleetdb.SeatRun) {
		doors[door+" recipe"] = run.Unset
		if slices.Contains(run.Env, "PLUGIN_LOG_DIR=/leaked") {
			t.Errorf("%s recipe carries the overlay's PLUGIN_LOG_DIR: %q", door, run.Env)
		}
	}
	shell := func(door, run string) {
		words := strings.Fields(run)
		var unset []string
		for index, word := range words {
			if word == "-u" && index+1 < len(words) {
				unset = append(unset, words[index+1])
			}
		}
		doors[door+" shell"] = unset
		if slices.Contains(words, "PLUGIN_LOG_DIR="+cmdparse.Quote("/leaked")) {
			t.Errorf("%s shell carries the overlay's PLUGIN_LOG_DIR: %q", door, run)
		}
	}
	headless := HeadlessRequest{Name: "worker", CWD: home, Home: home, PrimaryAccount: 1, Config: machine}
	for door, planner := range map[string]func(HeadlessRequest) (HeadlessPlan, error){
		"PlanCodex": PlanCodex, "PlanOpenCode": PlanOpenCode,
	} {
		for _, resume := range []string{"", "44444444-4444-4444-8444-444444444444"} {
			request := headless
			request.ResumeSessionID = resume
			plan, err := planner(request)
			if err != nil {
				t.Fatalf("%s resume %q: %v", door, resume, err)
			}
			recipe(door+resume, plan.SeatRun)
			shell(door+resume, plan.Run)
		}
	}
	if len(doors) != 8 {
		t.Fatalf("checked %d doors, want 8: %v", len(doors), doors)
	}
	for door, unset := range doors {
		if !slices.Contains(unset, "CLAUDECODE") {
			t.Fatalf("%s drops no CLAUDECODE, so it did not build its strip: %q", door, unset)
		}
		for _, name := range []string{"PFM_T_FIRST", "PFM_T_SECOND"} {
			if !slices.Contains(unset, name) {
				t.Errorf("%s keeps the overlay variable %s", door, name)
			}
		}
		if slices.Contains(unset, "PFM_T_OWN") {
			t.Errorf("%s drops the user's own PFM_T_OWN", door)
		}
	}
}
