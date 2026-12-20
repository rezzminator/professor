package action

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

func TestHeadlessForkCodexUsesRealForkAndSelectedAccount(t *testing.T) {
	machine := pfmconfig.Defaults("/tmp/fork-home", nil, "/tmp/fork-home/.codex")
	machine.CodexAccounts = []pfmconfig.CodexAccount{{ID: 1, Home: "/tmp/fork-home/.codex"}}
	plan, err := HeadlessFork(HeadlessForkRequest{
		Engine: pfmengine.Codex, SessionID: "thread-123", Name: "review fork",
		CWD: "/work/project", Home: "/tmp/fork-home", PrimaryAccount: 1,
		Config: machine,
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "env -u CLAUDE_CODE_SESSION_ID -u CLAUDECODE -u CLAUDE_CODE_CHILD_SESSION -u CLAUDE_CONFIG_DIR -u PFM_CLAUDE_CONFIG_DIR_DEFAULT -u CLAUDE_PROJECT_DIR -u ENABLE_PROMPT_CACHING_1H -u FORCE_PROMPT_CACHING_5M -u CLAUDE_CODE_PROMPT_CACHE_TTL -u CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL -u CACHE_LIVE_CONTROL_MAIN_TTL -u CACHE_LIVE_CONTROL_AGENTS_TTL -u CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT -u ANTHROPIC_BASE_URL -u ANTHROPIC_AUTH_TOKEN -u ANTHROPIC_API_KEY -u ANTHROPIC_MODEL -u ANTHROPIC_SMALL_FAST_MODEL -u CLAUDE_CODE_AUTO_COMPACT_WINDOW -u CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC -u CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK -u CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY -u CODEX_THREAD_ID -u SSH_CONNECTION -u SSH_CLIENT CODEX_HOME='/tmp/fork-home/.codex' codex --no-daemon --dangerously-bypass-approvals-and-sandbox 'fork' 'thread-123'"; plan.Run != want {
		t.Errorf("fork command = %q, want %q", plan.Run, want)
	}
}

func TestHeadlessForkWorkbench(t *testing.T) {
	for _, name := range []string{"Claude", "Claude no parent model", "Codex", "outside"} {
		t.Run(name, func(t *testing.T) {
			_, dir := actionWorkbenchFixture(t, `{"prompt":"scribe.md","effort":"xhigh","model":"sonnet"}`)
			home := t.TempDir()
			machine := testMachineConfig(home)
			machine.CodexAccounts = []pfmconfig.CodexAccount{{ID: 1, Home: home + "/.codex"}}
			request := HeadlessForkRequest{
				Engine:         pfmengine.Claude,
				SessionID:      "thread-123",
				Name:           "branch",
				CWD:            dir,
				Home:           home,
				PrimaryAccount: 1,
				Config:         machine,
				Model:          "opus",
			}
			request.Persona = workbench.Persona{
				Prompt: dir + "/.professor/scribe.md",
				Body:   "You are scribe.",
				Effort: "xhigh",
				Model:  "sonnet",
			}
			want := "'--resume' 'thread-123'"
			words := []string{
				"'--fork-session'",
				"'--system-prompt-file' " + cmdparse.Quote(request.Persona.Prompt),
				"'--effort' 'xhigh'",
				"'--model' 'opus'",
			}
			switch name {
			case "Claude no parent model":
				request.Model = ""
				words[3] = "'--model' 'sonnet'"
			case "Codex":
				request.Engine, request.Model = pfmengine.Codex, ""
				request.Persona = workbench.Persona{
					Prompt: "/work/acme/docs/duo/.professor/duo.md",
					Body:   "You are duo.",
					Effort: "high",
					Model:  "gpt-x",
				}
				want = `'--model' 'gpt-x' '-c' 'model_reasoning_effort="high"' '-c' 'developer_instructions="""` + "\n" + `You are duo."""' 'fork' 'thread-123'`
				words = nil
			case "outside":
				request.CWD = "/work/acme/src"
				request.Persona = workbench.Persona{}
				words = []string{"'--fork-session'", "'--model' 'opus'"}
			}
			plan, err := HeadlessFork(request)
			if err != nil {
				t.Fatal(err)
			}
			for _, word := range append(words, want) {
				if !strings.Contains(plan.Run, word) {
					t.Errorf("fork lacks %q: %s", word, plan.Run)
				}
			}
			if name == "outside" {
				control, err := (ClaudeSpawn{Purpose: PurposeResume, Home: home, Account: 1, Cache1H: &request.Cache1H, Resume: request.SessionID, Fork: true, Name: request.Name, Model: request.Model, Machine: machine}).ShellCommand()
				if err != nil || plan.Run != control {
					t.Fatalf("outside command = %q, want %q; err=%v", plan.Run, control, err)
				}
			}
		})
	}
}

func TestHeadlessForkCodexStatesSelectedHome(t *testing.T) {
	home := t.TempDir()
	machine := testMachineConfig(home)
	want := filepath.Join(home, ".codex-3")
	if err := os.Remove(filepath.Join(want, "auth.json")); err != nil {
		t.Fatal(err)
	}
	plan, err := HeadlessFork(HeadlessForkRequest{
		Engine: pfmengine.Codex, Name: "worker", CWD: "/work", SessionID: "s1",
		Home: home, PrimaryAccount: 3, Config: machine,
	})
	if err != nil || plan.CodexHome != want {
		t.Fatalf("plan CodexHome=%q error=%v; want %q", plan.CodexHome, err, want)
	}
}

// A fork bound for a Herdr seat carries a session id fixed before birth beside
// its resume and --fork-session, with its launch record; Codex has none to fix.
func TestHeadlessForkFixesTheForkID(t *testing.T) {
	home := t.TempDir()
	machine := testMachineConfig(home)
	machine.CodexAccounts = []pfmconfig.CodexAccount{{ID: 1, Home: home + "/.codex"}}
	const parent, fork = "b1111111-1111-4111-8111-111111111111", "f2222222-2222-4222-8222-222222222222"
	for _, tc := range []struct {
		name   string
		engine pfmengine.ID
		forkID string
		words  []string
		record *fleetdb.Launch
		err    string
	}{
		{
			name: "Claude with a fixed id", engine: pfmengine.Claude, forkID: fork,
			words:  []string{"--session-id", fork, "--resume", parent, "--fork-session"},
			record: &fleetdb.Launch{SessionID: fork, Engine: pfmengine.Claude, Account: 1, Cache1H: true},
		},
		{name: "Claude minting its id", engine: pfmengine.Claude, words: []string{"--resume", parent, "--fork-session"}},
		{name: "Codex with a fixed id", engine: pfmengine.Codex, forkID: fork, err: "a Codex fork takes no session id fixed before birth"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := HeadlessFork(HeadlessForkRequest{
				Engine: tc.engine, SessionID: parent, Name: "branch", CWD: "/work/alpha", Home: home,
				PrimaryAccount: 1, Cache1H: true, Config: machine, ForkID: tc.forkID,
			})
			if tc.err != "" {
				if err == nil || err.Error() != tc.err {
					t.Fatalf("HeadlessFork error = %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			args := strings.Join(plan.SeatRun.Args, "\x00")
			fixed := strings.Contains(args, "--session-id")
			if !strings.Contains(args, strings.Join(tc.words, "\x00")) || fixed != (tc.forkID != "") {
				t.Fatalf("fork argv %q, want the run %q", plan.SeatRun.Args, tc.words)
			}
			if !reflect.DeepEqual(plan.Record, tc.record) {
				t.Fatalf("launch record = %+v, want %+v", plan.Record, tc.record)
			}
		})
	}
}
