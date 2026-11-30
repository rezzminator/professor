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
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/workbench"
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

func TestCodexArgsForkVerbBadVerbAndInstructionsPointer(t *testing.T) {
	got, err := CodexArgs("", "", "", nil, CodexFork, "thread-1")
	if err != nil || !reflect.DeepEqual(got, []string{"fork", "thread-1"}) {
		t.Fatalf("fork = %q, %v", got, err)
	}
	for _, verb := range []string{"", "exec", "Resume"} {
		_, err := CodexArgs("", "", "", nil, verb, "thread-1")
		if err == nil || !strings.Contains(err.Error(), "neither") {
			t.Fatalf("verb %q err = %v", verb, err)
		}
	}
	_, err = CodexArgs("", "", "", nil, CodexFork, "a\nb")
	if err == nil || !strings.Contains(err.Error(), "safe session id") {
		t.Fatalf("unsafe fork id err = %v", err)
	}
	empty := ""
	got, err = CodexArgs("", "", "", &empty, "", "")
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

// The new-Codex and fork-Codex doors pin one persona rule: an applied persona
// (a prompt file) always emits the developer-instructions override, even over
// an empty body; a zero persona emits none; the door's own words come last.
func TestCodexNewAndForkPlansPinThePersonaOverride(t *testing.T) {
	override := func(body string) []string {
		return []string{"-c", "developer_instructions=\"\"\"\n" + body + "\"\"\""}
	}
	for _, test := range []struct {
		name    string
		persona workbench.Persona
		want    []string
	}{
		{"zero persona", workbench.Persona{}, nil},
		{"applied persona with an empty body", workbench.Persona{Prompt: "p.md"}, override("")},
		{"applied persona with a body", workbench.Persona{Prompt: "p.md", Body: "be brief"}, override("be brief")},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			machine := testMachineConfig(home)
			machine.CodexAccounts = []pfmconfig.CodexAccount{{ID: 1, Home: home + "/.codex"}}
			machine.Codex.Yolo = false
			autonomy := len(codexAutonomyArgs(false))
			plan, err := Synthesize(Request{
				Row:  compose.Row{Kind: compose.NewCodex, CWD: "/work/native"},
				Home: home, PrimaryAccount: 1, Config: machine, Prompt: "go", Persona: test.persona,
			})
			if err != nil {
				t.Fatal(err)
			}
			wantNew := append(append([]string{}, test.want...), "go")
			if got := plan.SeatRun.Args[autonomy:]; !reflect.DeepEqual(got, wantNew) {
				t.Fatalf("NewCodex words = %q, want %q", got, wantNew)
			}
			fork, err := HeadlessFork(HeadlessForkRequest{
				Engine: pfmengine.Codex, SessionID: "thread-123", Name: "branch", CWD: "/work",
				Home: home, PrimaryAccount: 1, Config: machine, Persona: test.persona,
			})
			if err != nil {
				t.Fatal(err)
			}
			wantFork := append(append([]string{}, test.want...), "fork", "thread-123")
			if got := fork.SeatRun.Args[autonomy:]; !reflect.DeepEqual(got, wantFork) {
				t.Fatalf("HeadlessFork words = %q, want %q", got, wantFork)
			}
		})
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
			codex, err := Synthesize(Request{
				Row:  compose.Row{Kind: compose.NewCodex, CWD: "/work/native"},
				Home: home, PrimaryAccount: 1, Config: machine,
			})
			if err != nil {
				t.Fatal(err)
			}
			check("NewCodex recipe", codex.SeatRun.Env, codexHome, test.want)
			resume, err := Synthesize(Request{
				Row:  compose.Row{Kind: compose.ResumeCodex, CWD: "/work/native", ID: "thread-1"},
				Home: home, PrimaryAccount: 1, Config: machine, FreshSocket: "/tmp/fresh.sock",
			})
			if err != nil {
				t.Fatal(err)
			}
			check("ResumeCodex recipe", resume.SeatRun.Env, codexHome, test.want)
			check(
				"ResumeCodex shell",
				strings.Fields(resume.Run),
				"CODEX_HOME="+cmdparse.Quote(home+"/.codex"),
				wantShell,
			)
			opencode, err := Synthesize(Request{
				Row:  compose.Row{Kind: compose.NewOpenCode, CWD: "/work/native"},
				Home: home, PrimaryAccount: 1, Config: machine, FreshSocket: "/tmp/fresh.sock",
				OpenCodeHerdrPlugin: "/plugins/herdr.mjs",
			})
			if err != nil {
				t.Fatal(err)
			}
			check(
				"NewOpenCode recipe",
				opencode.SeatRun.Env,
				`OPENCODE_CONFIG_CONTENT={"plugin":["file:///plugins/herdr.mjs"]}`,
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
