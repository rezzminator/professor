package action

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// An agent's row opens as the router's own line: the row's recorded account, else the primary, the cache mode,
// and the machine's and the agent's config where they are not the defaults. The line's environment strip is
// cmdlines.txt's.
func TestPlanAgent(t *testing.T) {
	home := t.TempDir()
	const id = "22222222-2222-4222-8222-222222222222"
	for _, test := range []struct {
		name            string
		row             compose.Row
		primary         int
		cache1H         bool
		path, line, err string
	}{
		{
			"no record",
			compose.Row{ID: id, CWD: "/work/a b"},
			2, false, "",
			"pfm internal agent-open --id '" + id + "' --cwd '/work/a b' --cache 5m --account 2", "",
		},
		{
			"recorded account",
			compose.Row{ID: id, CWD: "/work", Account: 3},
			2, true, "",
			"pfm internal agent-open --id '" + id + "' --cwd '/work' --cache 1h --account 3", "",
		},
		{
			"retired account",
			compose.Row{ID: id, CWD: "/work", Account: 9},
			1, false, "",
			"pfm internal agent-open --id '" + id + "' --cwd '/work' --cache 5m --account 1", "",
		},
		{
			"the default config",
			compose.Row{ID: id, CWD: "/work", ConfigDir: home + "/.claude/"},
			1, false, "",
			"pfm internal agent-open --id '" + id + "' --cwd '/work' --cache 5m --account 1", "",
		},
		{
			"configs of its own",
			compose.Row{ID: id, CWD: "/work", ConfigDir: "/store/two"},
			1, false, "/etc/pfm's.json",
			`pfm --config '/etc/pfm'"'"'s.json' internal agent-open --id '` + id +
				"' --cwd '/work' --cache 5m --account 1 --config '/store/two'", "",
		},
		{
			"off the roster",
			compose.Row{ID: id, CWD: "/work"},
			4, false, "", "",
			"requested Claude account 4 is not in the configured roster",
		},
		{
			"no account",
			compose.Row{ID: id, CWD: "/work"},
			0, false, "", "",
			"requested Claude account 0 is not in the configured roster",
		},
		{"NUL", compose.Row{ID: id, CWD: "/work/a\x00b"}, 1, false, "", "", "action values cannot contain NUL"},
		{"no id", compose.Row{CWD: "/work"}, 1, false, "", "", "agent action requires id and cwd"},
		{"no directory", compose.Row{ID: id}, 1, false, "", "", "agent action requires id and cwd"},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.row.Kind = compose.Agent
			machine := testMachineConfig(home)
			machine.Path = test.path
			line, err := planAgent(Request{
				Row: test.row, PrimaryAccount: test.primary, Cache1H: test.cache1H, Home: home, Config: machine,
			})
			told := ""
			if err != nil {
				told = err.Error()
			}
			if got := strings.TrimPrefix(line, hygiene+" "); got != test.line || told != test.err {
				t.Errorf("planAgent = %q, %q; want %q, %q", got, told, test.line, test.err)
			}
		})
	}
}

func TestReaderGateUsesInjectedTerminalChannel(t *testing.T) {
	var output bytes.Buffer
	reboot, err := (ReaderGate{
		Reader: strings.NewReader("S"),
		Writer: &output,
	}).Confirm(context.Background(), GateRequest{
		Name:           "Builder",
		BirthAccount:   2,
		PrimaryAccount: 1,
		BirthCache1H:   false,
		WantCache1H:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reboot ||
		output.String() != `
⚠ birth env ≠ picker — Builder is live
  account  2 → 1
  cache    ⏳ 5m → ⚡ 1h
Enter attaches as-is · s reboots to match
❯ 
` {
		t.Fatalf("gate reboot=%v output=%q", reboot, output.String())
	}
}

func writeActionFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestLauncherIdentity is the shim's door: whatever a user types after
// `claude`, pfm may pin a fresh --session-id only when Claude starts a brand-new
// session, and may record a launch only under the id that session really has.
func TestLauncherIdentity(t *testing.T) {
	for _, scenario := range []struct {
		name       string
		args       []string
		identity   string
		continuing bool
	}{
		{name: "fresh", args: []string{"--model", "opus"}},
		{name: "resume", args: []string{"--resume", "R"}, identity: "R"},
		{name: "resume equals", args: []string{"--resume=R"}, identity: "R"},
		{name: "short resume", args: []string{"-r", "R"}, identity: "R"},
		{name: "resume picker", args: []string{"--resume"}, continuing: true},
		{name: "short resume picker", args: []string{"-r"}, continuing: true},
		{name: "resume picker then flag", args: []string{"--resume", "--model", "opus"}, continuing: true},
		{name: "explicit", args: []string{"--session-id", "S"}, identity: "S"},
		{name: "continue", args: []string{"--continue"}, continuing: true},
		{name: "fork keeps parent unrecorded", args: []string{"--resume", "P", "--fork-session"}, continuing: true},
		{
			name:     "fork with its own id",
			args:     []string{"--resume", "P", "--fork-session", "--session-id", "F"},
			identity: "F",
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			identity, _, continuing := LauncherIdentity(scenario.args)
			if identity != scenario.identity || continuing != scenario.continuing {
				t.Fatalf("LauncherIdentity(%q) = %q, continuing %t; want %q, %t",
					scenario.args, identity, continuing, scenario.identity, scenario.continuing)
			}
		})
	}
}

func TestLauncherResumeTarget(t *testing.T) {
	const id = "33333333-3333-4333-8333-333333333333"
	for _, scenario := range []struct {
		name string
		args []string
		want string
	}{
		{"resume", []string{"--resume", id}, id},
		{"short resume", []string{"-r", id}, id},
		{"resume equals", []string{"--resume=" + id}, id},
		{"fork from a transcript path", []string{
			"--session-id", "F", "--fork-session", "--resume", "/p/" + id + ".jsonl",
		}, id},
		{"resume equals a transcript path", []string{"--resume=/p/" + id + ".jsonl"}, id},
		{"bare resume", []string{"--resume"}, ""},
		{"resume picker then flag", []string{"--resume", "--model", "opus"}, ""},
		{"continue", []string{"--continue"}, ""},
		{"not a session id", []string{"--resume", "my-session"}, ""},
		{"transcript path of no session", []string{"--resume", "/p/notes.jsonl"}, ""},
		{"no resume", []string{"--model", "opus"}, ""},
		{"no args", nil, ""},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			if got := LauncherResumeTarget(scenario.args); got != scenario.want {
				t.Fatalf("LauncherResumeTarget(%q) = %q, want %q", scenario.args, got, scenario.want)
			}
		})
	}
}

// Every action door that starts a Codex TUI runs it in-process, off the shared app-server daemon whose
// hooks reach no pane: chat new and the MCP new tool (PlanCodex), chat open, the picker's and FleetView's
// resume and Herdr's agent_resume (ResumeCodex). The flag sits right after
// the binary word; these doors carry only pfm-built arguments, so no user transport can arrive.
func TestCodexDoorsRunInProcess(t *testing.T) {
	home := t.TempDir()
	machine := testMachineConfig(home)
	machine.CodexAccounts = []pfmconfig.CodexAccount{{ID: 1, Home: filepath.Join(home, ".codex")}}
	machine.Codex.Yolo = false
	request := HeadlessRequest{
		Engine: pfmengine.Codex, Name: "worker", CWD: "/work", Home: home, PrimaryAccount: 1, Config: machine,
	}
	const fresh = "env -u CLAUDE_CODE_SESSION_ID -u CLAUDECODE -u CLAUDE_CODE_CHILD_SESSION -u CLAUDE_CONFIG_DIR -u PFM_CLAUDE_CONFIG_DIR_DEFAULT -u CLAUDE_PROJECT_DIR -u ENABLE_PROMPT_CACHING_1H -u FORCE_PROMPT_CACHING_5M -u CLAUDE_CODE_PROMPT_CACHE_TTL -u CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL -u CACHE_LIVE_CONTROL_MAIN_TTL -u CACHE_LIVE_CONTROL_AGENTS_TTL -u CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT -u ANTHROPIC_BASE_URL -u ANTHROPIC_AUTH_TOKEN -u ANTHROPIC_API_KEY -u ANTHROPIC_MODEL -u ANTHROPIC_SMALL_FAST_MODEL -u CLAUDE_CODE_AUTO_COMPACT_WINDOW -u CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC -u CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK -u CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY -u CODEX_THREAD_ID -u SSH_CONNECTION -u SSH_CLIENT CODEX_HOME='{root}/001/.codex' codex --no-daemon --sandbox workspace-write"
	for resume, want := range map[string]string{
		"": fresh, "44444444-4444-4444-8444-444444444444": fresh + " 'resume' '44444444-4444-4444-8444-444444444444'",
	} {
		request.ResumeSessionID = resume
		plan, err := HeadlessRun(request)
		if err != nil {
			t.Fatal(err)
		}
		if got := rooted(t, plan.Run); got != want {
			t.Errorf("Codex run resuming %q = %q, want %q", resume, got, want)
		}
	}
}

func TestNativeRecipesRetainTypedLaunch(t *testing.T) {
	home := t.TempDir()
	machine := testMachineConfig(home)
	machine.OpenCodeAccounts = []pfmconfig.OpenCodeAccount{{ID: 2, Home: home + "/opencode"}}
	machine.OpenCode.Binary = "/opt/open code"
	machine.Codex.Binary = "/opt/codex stable"
	t.Setenv("CLAUDECODE", "stale")
	t.Setenv("CLAUDE_CODE_SSE_PORT", "stale-port")
	request := HeadlessRequest{
		Name: "worker", CWD: "/work/native", Home: home, PrimaryAccount: 2,
		Prompt: "a 'quoted' prompt", Config: machine,
	}
	codex, err := PlanCodex(request)
	if err != nil {
		t.Fatal(err)
	}
	opencode, err := PlanOpenCode(request)
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range []*fleetdb.SeatRun{codex.SeatRun, opencode.SeatRun} {
		if run.CWD != request.CWD || lastEnvironmentValueNative(run.Env, "CLAUDECODE") != "" {
			t.Errorf("native recipe = %+v", run)
		}
	}
	account, _ := machine.CodexAccountByID(2)
	if run := codex.SeatRun; run.Binary != machine.Codex.Binary || run.Args[0] != pfmengine.CodexNoDaemon ||
		lastEnvironmentValueNative(run.Env, "CODEX_HOME") != account.Home {
		t.Errorf("Codex native recipe = %+v", run)
	}
	if run := opencode.SeatRun; run.Binary != machine.OpenCode.Binary ||
		lastEnvironmentValueNative(run.Env, "CLAUDE_CODE_SSE_PORT") != "" ||
		!slices.Equal(run.Args, []string{request.CWD, "--prompt", request.Prompt}) {
		t.Errorf("OpenCode native recipe = %+v", run)
	}
}
