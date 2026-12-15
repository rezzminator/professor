package chat

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestResumeNativeRecipePreservesEachRegisteredEngine(t *testing.T) {
	for _, tc := range []struct {
		engine     pfmengine.ID
		args, want []string
	}{
		{pfmengine.Codex, []string{"--model", "custom", "-c", "reasoning_effort=high", "resume", "old"}, []string{"--model", "custom", "-c", "reasoning_effort=high", "resume", "same-session"}},
		{pfmengine.Codex, []string{"--no-daemon", "--dangerously-bypass-approvals-and-sandbox", "resume", "old", "PRIVATE PROMPT"}, []string{"--no-daemon", "--dangerously-bypass-approvals-and-sandbox", "resume", "same-session"}},
		{pfmengine.Codex, []string{"--no-daemon", "--full-auto", "PRIVATE PROMPT"}, []string{"--no-daemon", "--full-auto", "resume", "same-session"}},
		{pfmengine.OpenCode, []string{"--continue", "--session", "old", "/work/project"}, []string{"--session", "same-session", "/work/project"}},
		{pfmengine.OpenCode, []string{"--model", "custom", "--session", "old", "/work/project"}, []string{"--model", "custom", "--session", "same-session", "/work/project"}},
	} {
		t.Run(string(tc.engine), func(t *testing.T) {
			run, err := resumeNativeRun(
				fleetdb.SeatRun{Binary: "custom", CWD: "/work/project", Args: tc.args, Env: []string{"ACCOUNT=3"}},
				fleetdb.Seat{Engine: string(tc.engine), SessionID: "same-session"}, config.Config{}, io.Discard,
			)
			if err == nil {
				run, err = resumeNativeRun(
					run,
					fleetdb.Seat{Engine: string(tc.engine), SessionID: "same-session"},
					config.Config{}, io.Discard,
				)
			}
			if err != nil || !slices.Equal(run.Args, tc.want) || !slices.Equal(run.Env, []string{"ACCOUNT=3"}) {
				t.Fatalf("recipe=%+v err=%v want=%q", run, err, tc.want)
			}
		})
	}
}

// A recorded recipe pfm cannot read costs only the unreadable words, never the
// resume: the chat restores on its session with a warning naming the loss.
func TestRestoredRecipeKeepsTheResumeOnABadRecord(t *testing.T) {
	for _, tc := range []struct {
		name       string
		engine     pfmengine.ID
		args, want []string
		warn       string
		themeSync  bool
	}{
		{
			"an unparsable Claude recipe resumes with default args", pfmengine.Claude,
			[]string{"--model", "opus", "--settings"},
			[]string{"--resume", "same-session"},
			`pfm WARN: chat "keeper": restored recipe unparsable (--settings requires a value); resuming with default launch args` + "\n",
			false,
		},
		{
			"an unrefreshable theme pin resumes as recorded", pfmengine.Claude,
			[]string{"--settings", "{"},
			[]string{"--settings", "{", "--resume", "same-session"},
			`pfm WARN: chat "keeper": restored recipe --settings: unexpected end of JSON input; ` +
				"left to Claude as written\n" + `pfm WARN: chat "keeper": restored theme pin not refreshed ` +
				`(refresh theme pin: parse settings: unexpected end of JSON input); ` +
				"resuming with the recorded settings\n",
			true,
		},
		{
			"an ambiguous unregistered flag is dropped with its value", pfmengine.Codex,
			[]string{"--mystery", "value", "--model", "custom", "resume", "old"},
			[]string{"--model", "custom", "resume", "same-session"},
			`pfm WARN: chat "keeper": restored recipe flag --mystery has an ambiguous value; dropped` + "\n",
			false,
		},
		{
			"a stripped flag missing its value strips alone", pfmengine.OpenCode,
			[]string{"--model", "custom", "--session"},
			[]string{"--model", "custom", "--session", "same-session", "/work/project"},
			"",
			false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.themeSync {
				home := t.TempDir()
				t.Setenv(paths.EnvHome, home)
				statePath := filepath.Join(home, ".local", "state", "pfm", "theme", "state.json")
				if err := atomicfile.Write(statePath, []byte(`{"enabled":true}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var stderr strings.Builder
			run, err := resumeNativeRun(
				fleetdb.SeatRun{Binary: "fixture", CWD: "/work/project", Args: tc.args},
				fleetdb.Seat{Name: "keeper", Engine: string(tc.engine), SessionID: "same-session"},
				config.Config{}, &stderr,
			)
			if err != nil || !slices.Equal(run.Args, tc.want) || stderr.String() != tc.warn {
				t.Fatalf(
					"args=%q err=%v stderr=%q; want args=%q stderr=%q",
					run.Args,
					err,
					stderr.String(),
					tc.want,
					tc.warn,
				)
			}
		})
	}
}

func TestRestoredRecipeRechecksThemeSync(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		pinned      bool
	}{
		{"enabled", `{"enabled":true}`, false},
		{"disabled", `{"enabled":false}`, true},
		{"malformed", `{`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv(paths.EnvHome, home)
			statePath := filepath.Join(home, ".local", "state", "pfm", "theme", "state.json")
			if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(statePath, []byte(tc.state), 0o600); err != nil {
				t.Fatal(err)
			}
			run, err := resumeNativeRun(
				fleetdb.SeatRun{Binary: "fixture", Args: []string{
					claudelaunch.SettingsFlag, `{"theme":"custom:launch-pin","counter":9007199254740993}`,
				}},
				fleetdb.Seat{Engine: string(pfmengine.Claude), SessionID: "same-session"}, config.Config{}, io.Discard,
			)
			if err != nil {
				t.Fatal(err)
			}
			var settings map[string]json.RawMessage
			if err := json.Unmarshal([]byte(run.Args[1]), &settings); err != nil {
				t.Fatal(err)
			}
			if _, pinned := settings["theme"]; pinned != tc.pinned {
				t.Fatalf("restored theme pin=%t, want %t: %s", pinned, tc.pinned, run.Args[1])
			}
			if string(settings["counter"]) != "9007199254740993" ||
				!slices.Equal(run.Args[2:], []string{"--resume", "same-session"}) {
				t.Fatalf("non-theme recipe changed: %q", run.Args)
			}
		})
	}
}

func TestRestoredRecipeNeverResendsPromptAfterBooleanFlags(t *testing.T) {
	run, err := resumeNativeRun(
		fleetdb.SeatRun{
			Binary: "fixture",
			Args: []string{
				"--allow-dangerously-skip-permissions",
				"--dangerously-skip-permissions",
				"PRIVATE PROMPT",
				"--settings",
				"{}",
			},
		},
		fleetdb.Seat{Engine: string(pfmengine.Claude), SessionID: "same-session"}, config.Config{}, io.Discard,
	)
	want := []string{
		"--allow-dangerously-skip-permissions",
		"--dangerously-skip-permissions",
		"--settings",
		"{}",
		"--resume",
		"same-session",
	}
	if err != nil || !slices.Equal(run.Args, want) {
		t.Fatalf("recovery argv=%q err=%v want=%q", run.Args, err, want)
	}
}

// A restored auto-mode chat keeps --permission-mode and its value.
func TestRestoredRecipeKeepsAutoPermissionMode(t *testing.T) {
	run, err := resumeNativeRun(
		fleetdb.SeatRun{
			Binary: "fixture",
			Args: []string{
				"--allow-dangerously-skip-permissions",
				"--permission-mode",
				"auto",
				"PRIVATE PROMPT",
				"--settings",
				"{}",
			},
		},
		fleetdb.Seat{Engine: string(pfmengine.Claude), SessionID: "same-session"}, config.Config{}, io.Discard,
	)
	want := []string{
		"--allow-dangerously-skip-permissions",
		"--permission-mode",
		"auto",
		"--settings",
		"{}",
		"--resume",
		"same-session",
	}
	if err != nil || !slices.Equal(run.Args, want) {
		t.Fatalf("restored argv=%q err=%v want=%q", run.Args, err, want)
	}
}

// The restored Claude tail is the launch door's own session wording, not a
// second spelling: birth identity words are stripped, then SessionArgs names the id.
func TestRestoredClaudeTailIsTheLaunchSessionWording(t *testing.T) {
	run, err := resumeNativeRun(
		fleetdb.SeatRun{Binary: "fixture", Args: []string{
			"--model", "opus", "--session-id", "birth-id", "--resume", "old-id", "--fork-session",
		}},
		fleetdb.Seat{Engine: string(pfmengine.Claude), SessionID: "same-session"}, config.Config{}, io.Discard,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := claudelaunch.SessionArgs("", "same-session", false)
	if len(run.Args) < len(want) || !slices.Equal(run.Args[len(run.Args)-len(want):], want) {
		t.Fatalf("restored tail = %q, want suffix %q", run.Args, want)
	}
	for _, gone := range []string{"birth-id", "old-id", "--fork-session"} {
		if slices.Contains(run.Args, gone) {
			t.Fatalf("birth identity %q survived: %q", gone, run.Args)
		}
	}
	if !slices.Contains(run.Args, "opus") {
		t.Fatalf("birth setting lost: %q", run.Args)
	}
}
