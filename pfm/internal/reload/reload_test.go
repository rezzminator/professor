package reload

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

type fakeReloadTmux struct {
	dead       bool
	literal    string
	respawn    string
	respawnCWD string
	displays   []string
	selector   bool
	displayErr error
	leaveErr   error
}

func (tmux *fakeReloadTmux) ListPanes(context.Context, string) ([]Pane, error) {
	return []Pane{{ID: "%7", Dead: tmux.dead, PID: 700}}, nil
}
func (*fakeReloadTmux) SetRemain(context.Context, string, string, bool) error { return nil }
func (*fakeReloadTmux) KillPane(context.Context, string, string) error        { return nil }
func (tmux *fakeReloadTmux) LeaveCopyMode(context.Context, pfmcall.Target) (bool, error) {
	return false, tmux.leaveErr
}

func (tmux *fakeReloadTmux) CaptureTarget(ctx context.Context, target pfmcall.Target, _ int) (string, error) {
	return tmux.CaptureScreen(ctx, target)
}

func (tmux *fakeReloadTmux) CaptureScreen(context.Context, pfmcall.Target) (string, error) {
	if tmux.selector {
		return "Claude\n❯ \n❯ 1. choose", nil
	}
	if tmux.literal == "/exit" {
		return "Claude\n❯ /exit", nil
	}
	return "Claude\n❯ ", nil
}

func (tmux *fakeReloadTmux) CaptureStyled(ctx context.Context, target pfmcall.Target) (string, error) {
	return tmux.CaptureScreen(ctx, target)
}

func (tmux *fakeReloadTmux) SendKey(_ context.Context, _ pfmcall.Target, key string) error {
	if key == "Enter" && tmux.literal == "/exit" {
		tmux.dead = true
	}
	return nil
}

func (tmux *fakeReloadTmux) SendLiteral(_ context.Context, _ pfmcall.Target, value string) error {
	tmux.literal = value
	return nil
}

// SendPaste draws a pasted follow-up as its draft, the way typed text is.
func (tmux *fakeReloadTmux) SendPaste(_ context.Context, _ pfmcall.Target, value string) error {
	tmux.literal = value
	return nil
}

func (tmux *fakeReloadTmux) Respawn(_ context.Context, _, _, cwd, command string) error {
	tmux.respawn = command
	tmux.respawnCWD = cwd
	tmux.dead = false
	return nil
}

func (tmux *fakeReloadTmux) Display(_ context.Context, _, _, message string) error {
	tmux.displays = append(tmux.displays, message)
	return tmux.displayErr
}

type fakeReloadProc struct {
	pids   []int
	argv   map[int][]string
	cmdErr map[int]error
	stat   map[int]gather.ProcStat
}

func (proc fakeReloadProc) PIDs() ([]int, error) { return proc.pids, nil }
func (proc fakeReloadProc) Cmdline(pid int) ([]string, error) {
	if err := proc.cmdErr[pid]; err != nil {
		return nil, err
	}
	return proc.argv[pid], nil
}
func (fakeReloadProc) Environ(int) (map[string]string, error)     { return nil, nil }
func (proc fakeReloadProc) Stat(pid int) (gather.ProcStat, error) { return proc.stat[pid], nil }

type delayedThenTmux struct {
	fakeReloadTmux
	ready     bool
	submitted bool
	marker    string
}

type delayedExitRenderTmux struct {
	fakeReloadTmux
	exitRendered     bool
	earlySubmitCount int
}

type neverExitRenderTmux struct {
	fakeReloadTmux
	enterCount int
}

func (tmux *neverExitRenderTmux) CaptureScreen(context.Context, pfmcall.Target) (string, error) {
	return "Codex\n› ", nil
}

func (tmux *neverExitRenderTmux) SendKey(_ context.Context, _ pfmcall.Target, key string) error {
	if key == "Enter" && tmux.literal == "/exit" {
		tmux.enterCount++
	}
	return nil
}

func (tmux *delayedExitRenderTmux) CaptureScreen(context.Context, pfmcall.Target) (string, error) {
	if tmux.literal == "/exit" {
		tmux.exitRendered = true
		return "Codex\n› /exit", nil
	}
	return "Codex\n› ", nil
}

func (tmux *delayedExitRenderTmux) SendKey(_ context.Context, _ pfmcall.Target, key string) error {
	if key != "Enter" || tmux.literal != "/exit" {
		return nil
	}
	if !tmux.exitRendered {
		tmux.earlySubmitCount++
		return nil
	}
	tmux.dead = true
	return nil
}

func (tmux *delayedThenTmux) CaptureScreen(context.Context, pfmcall.Target) (string, error) {
	marker := tmux.marker
	if marker == "" {
		marker = "❯"
	}
	if tmux.respawn == "" {
		if tmux.literal == "/exit" {
			return "Chat\n" + marker + " /exit", nil
		}
		return "Chat\n" + marker + " ", nil
	}
	tmux.ready = true
	draft := tmux.literal
	if draft == "" || draft == "/exit" {
		return "Chat\n" + marker + " ", nil
	}
	if tmux.submitted {
		// Submitted text remains in scrollback while the active composer is
		// empty. Submit proof must inspect the composer, not the whole pane.
		return marker + " " + draft + "\nWorking\n" + wrapComposer(marker, "", 60), nil
	}
	return "Chat\n" + wrapComposer(marker, draft, 60), nil
}

// wrapComposer renders a multiline TUI draft with its marker only on row one.
func wrapComposer(marker, text string, width int) string {
	rule := strings.Repeat("─", width)
	runes := []rune(text)
	rows := []string{}
	for start := 0; start < len(runes); start += width {
		end := start + width
		if end > len(runes) {
			end = len(runes)
		}
		rows = append(rows, string(runes[start:end]))
	}
	if len(rows) == 0 {
		rows = []string{""}
	}
	block := []string{rule, marker + " " + rows[0]}
	for _, row := range rows[1:] {
		block = append(block, "  "+row)
	}
	return strings.Join(append(block, rule), "\n")
}

func (tmux *delayedThenTmux) SendKey(_ context.Context, _ pfmcall.Target, key string) error {
	if key != "Enter" {
		return nil
	}
	switch {
	case tmux.literal == "/exit":
		tmux.dead = true
	case tmux.literal != "":
		tmux.submitted = true
	}
	return nil
}

type promptReadyProc struct{ tmux *delayedThenTmux }

func (proc promptReadyProc) PIDs() ([]int, error) {
	if !proc.tmux.ready {
		return nil, errors.New("Claude has not reached its prompt")
	}
	return []int{801}, nil
}

type respawnPIDTmux struct {
	delayedThenTmux
	oldPID int
	newPID int
}

func (tmux *respawnPIDTmux) ListPanes(context.Context, string) ([]Pane, error) {
	pid := tmux.oldPID
	if tmux.respawn != "" {
		pid = tmux.newPID
	}
	return []Pane{{ID: "%7", Dead: tmux.dead, PID: pid}}, nil
}

type respawnPromptProc struct{ tmux *respawnPIDTmux }

func (proc respawnPromptProc) PIDs() ([]int, error) {
	if !proc.tmux.ready {
		return nil, errors.New("Claude has not reached its prompt")
	}
	return []int{801}, nil
}
func (respawnPromptProc) Cmdline(int) ([]string, error) { return []string{"claude"}, nil }
func (respawnPromptProc) Environ(int) (map[string]string, error) {
	return map[string]string{}, nil
}

func (proc respawnPromptProc) Stat(pid int) (gather.ProcStat, error) {
	if pid == 801 {
		return gather.ProcStat{ParentPID: proc.tmux.newPID}, nil
	}
	return gather.ProcStat{ParentPID: 1}, nil
}
func (promptReadyProc) Cmdline(int) ([]string, error) { return []string{"claude"}, nil }
func (promptReadyProc) Environ(int) (map[string]string, error) {
	return map[string]string{}, nil
}

func (promptReadyProc) Stat(pid int) (gather.ProcStat, error) {
	if pid == 801 {
		return gather.ProcStat{ParentPID: 700}, nil
	}
	return gather.ProcStat{ParentPID: 1}, nil
}

func TestSessionFromCrumbUsesPaneSpecificIdentity(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "probe-1.%7"), []byte("/transcripts/pane.jsonl\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "probe-1"), []byte("/transcripts/socket.jsonl\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id, path, err := SessionFromCrumb(dir, "probe-1", "%7")
	if err != nil {
		t.Fatal(err)
	}
	if id != "pane" || path != "/transcripts/pane.jsonl" {
		t.Fatalf("identity = %q/%q", id, path)
	}
}

func TestSessionFromPaneCrumbRequiresExactValidatedBinding(t *testing.T) {
	dir := t.TempDir()
	const socket = "cc-1-2-3"
	if err := os.WriteFile(filepath.Join(dir, socket+".%7"), []byte("/transcripts/pane.jsonl\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, socket), []byte("/transcripts/socket.jsonl\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id, path, err := SessionFromPaneCrumb(dir, socket, "%7")
	if err != nil || id != "pane" || path != "/transcripts/pane.jsonl" {
		t.Fatalf("exact pane identity = %q/%q err=%v", id, path, err)
	}
	id, path, err = SessionFromPaneCrumb(dir, socket, "%8")
	if err != nil || id != "" || path != "" {
		t.Fatalf("missing pane borrowed socket fallback = %q/%q err=%v", id, path, err)
	}
	if _, _, err := SessionFromPaneCrumb(dir, socket, "bad"); !errors.Is(err, ErrInvalidPaneCrumb) {
		t.Fatalf("invalid pane error = %v, want ErrInvalidPaneCrumb", err)
	}
	if _, _, err := SessionFromPaneCrumb("relative", socket, "%7"); err == nil ||
		!strings.Contains(err.Error(), "not absolute") {
		t.Fatalf("relative breadcrumb directory error = %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, socket+".%9"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := SessionFromPaneCrumb(dir, socket, "%9"); err == nil ||
		!strings.Contains(err.Error(), "read reload breadcrumb") {
		t.Fatalf("pane breadcrumb read error = %v", err)
	}
}

func TestTranscriptCWDReadsARecordBeforeTheSummary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.jsonl")
	content := `{"type":"summary","message":"not a cwd"}` + "\n" + `{"cwd":"/jail/project","message":"start"}` + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := TranscriptCWD(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != "/jail/project" {
		t.Fatalf("cwd = %q", got)
	}
}

func TestRunRefusesAnOverlappingPaneReload(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, ".probe-1.%7.reloadlock")
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	_, err = runOnFake(t,
		context.Background(),
		Request{
			Engine:     pfmengine.Claude,
			SocketPath: "/tmp/probe-1",
			Pane:       "%7",
			Account:    2,
			AccountIDs: []int{2},
		},
		Options{SIDDir: dir, Delay: -1, Poll: -1, IdleTries: 3},
		nil,
		nil,
		nil,
	)
	if err == nil || err.Error() != "another reload of this pane is already in flight" {
		t.Fatalf("overlap error = %v", err)
	}
}

type queuedThenTmux struct {
	delayedThenTmux
	submissions int
}

func (tmux *queuedThenTmux) SendKey(ctx context.Context, target pfmcall.Target, key string) error {
	if key == "Enter" && tmux.literal == "S" && !tmux.submitted {
		tmux.submissions++
	}
	return tmux.delayedThenTmux.SendKey(ctx, target, key)
}

func TestRunMarksSelectorRefusalOnlyWhenPaneWasTold(t *testing.T) {
	for _, displayErr := range []error{nil, errors.New("display failed")} {
		tmux := &fakeReloadTmux{selector: true, displayErr: displayErr}
		_, err := runOnFake(t, context.Background(), Request{
			Engine: pfmengine.Claude, SocketPath: "/tmp/probe-1", Pane: "%7",
			SessionID: "11111111-1111-4111-8111-111111111111", Account: 1,
			AccountIDs: []int{1}, Machine: reloadTestMachine("", t.TempDir()),
		}, Options{SIDDir: t.TempDir(), Delay: -1, Poll: -1, ExitTries: 2}, tmux, nil, nil)
		if err == nil || PaneTold(err) != (displayErr == nil) || len(tmux.displays) != 1 || tmux.literal != "" {
			t.Fatalf("display=%v error=%v told=%t", displayErr, err, PaneTold(err))
		}
	}
}

func reloadTestMachine(systemPrompt, home string) pfmconfig.Config {
	for _, id := range []int{1, 2} {
		dir := pfmconfig.DefaultAccountDir(home, id)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			panic(fmt.Sprintf("fixture account dir %s: %v", dir, err))
		}
	}
	return pfmconfig.Config{
		Claude: pfmconfig.ClaudePrefs{PermissionMode: pfmconfig.PermissionBypass, SystemPrompt: systemPrompt},
		Accounts: []pfmconfig.Account{
			{ID: 1, ConfigDir: pfmconfig.DefaultAccountDir(home, 1)},
			{ID: 2, ConfigDir: pfmconfig.DefaultAccountDir(home, 2)},
		},
	}
}

func TestCodexRunUsesTheSelectedHomeAndRosterPolicy(t *testing.T) {
	prompt := strings.Repeat("0123456789abcdef", 820) + ` a triple quote """ and slash \\ survive`
	run, err := engineRun(Request{
		Engine:        "cx",
		Account:       9,
		CodexHome:     "/jail/codex/9",
		CodexBinary:   "/opt/codex safe",
		CodexYolo:     false,
		SessionID:     "019ff700-0000-7000-8000-000000000001",
		PromptChannel: prompt,
	})
	if err != nil {
		t.Fatal(err)
	}
	escaped := strings.ReplaceAll(prompt, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"""`, `\"\"\"`)
	developerInstructions := cmdparse.Quote("developer_instructions=\"\"\"\n" + escaped + "\"\"\"")
	roleless, err := codexRun(Request{SessionID: "019ff700-0000-7000-8000-000000000001"})
	if got, want := strings.Replace(
		run,
		developerInstructions,
		"{instructions}",
		1,
	)+"\n"+roleless+"\n"+fmt.Sprint(
		err,
	), "env -u CLAUDE_CODE_SESSION_ID -u CLAUDECODE -u CLAUDE_CODE_CHILD_SESSION -u CLAUDE_CONFIG_DIR -u PFM_CLAUDE_CONFIG_DIR_DEFAULT -u CLAUDE_PROJECT_DIR -u ENABLE_PROMPT_CACHING_1H -u FORCE_PROMPT_CACHING_5M -u CLAUDE_CODE_PROMPT_CACHE_TTL -u CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL -u CACHE_LIVE_CONTROL_MAIN_TTL -u CACHE_LIVE_CONTROL_AGENTS_TTL -u CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT -u ANTHROPIC_BASE_URL -u ANTHROPIC_AUTH_TOKEN -u ANTHROPIC_API_KEY -u ANTHROPIC_MODEL -u ANTHROPIC_SMALL_FAST_MODEL -u CLAUDE_CODE_AUTO_COMPACT_WINDOW -u CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC -u CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK -u CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY -u CODEX_THREAD_ID -u SSH_CONNECTION -u SSH_CLIENT CODEX_HOME='/jail/codex/9' '/opt/codex safe' --no-daemon --sandbox workspace-write -c {instructions} resume '019ff700-0000-7000-8000-000000000001'\nenv -u CLAUDE_CODE_SESSION_ID -u CLAUDECODE -u CLAUDE_CODE_CHILD_SESSION -u CLAUDE_CONFIG_DIR -u PFM_CLAUDE_CONFIG_DIR_DEFAULT -u CLAUDE_PROJECT_DIR -u ENABLE_PROMPT_CACHING_1H -u FORCE_PROMPT_CACHING_5M -u CLAUDE_CODE_PROMPT_CACHE_TTL -u CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL -u CACHE_LIVE_CONTROL_MAIN_TTL -u CACHE_LIVE_CONTROL_AGENTS_TTL -u CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT -u ANTHROPIC_BASE_URL -u ANTHROPIC_AUTH_TOKEN -u ANTHROPIC_API_KEY -u ANTHROPIC_MODEL -u ANTHROPIC_SMALL_FAST_MODEL -u CLAUDE_CODE_AUTO_COMPACT_WINDOW -u CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC -u CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK -u CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY -u CODEX_THREAD_ID -u SSH_CONNECTION -u SSH_CLIENT codex --no-daemon --sandbox workspace-write resume '019ff700-0000-7000-8000-000000000001'\n<nil>"; got != want {
		t.Fatalf("role run, roleless run, error = %q, want %q", got, want)
	}
}

// TestCodexRespawnCarriesThePluginLogDir: the respawn assigns PLUGIN_LOG_DIR as
// the Claude accounts' settings.json set it, the launching environment's value
// winning, none when unconfigured (action.LaunchPluginLogEnv).
func TestCodexRespawnCarriesThePluginLogDir(t *testing.T) {
	for _, test := range []struct {
		name, environ, settings string
		want                    []string
	}{
		{"configured", "", `{"env":{"PLUGIN_LOG_DIR":"/configured"}}`, []string{"PLUGIN_LOG_DIR=" + cmdparse.Quote("/configured")}},
		{
			"launching environment wins", "/explicit", `{"env":{"PLUGIN_LOG_DIR":"/configured"}}`,
			[]string{"PLUGIN_LOG_DIR=" + cmdparse.Quote("/explicit")},
		},
		{"unconfigured", "", `{}`, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("PLUGIN_LOG_DIR", test.environ)
			account := t.TempDir()
			if err := os.WriteFile(filepath.Join(account, "settings.json"), []byte(test.settings), 0o600); err != nil {
				t.Fatal(err)
			}
			run, err := codexRun(Request{
				SessionID: "019ff700-0000-7000-8000-000000000001", CodexHome: "/jail/codex/9",
				Machine: pfmconfig.Config{Accounts: []pfmconfig.Account{{
					ID: 1, ConfigDir: account,
					Claude: &pfmconfig.ClaudePrefs{
						Settings: map[string]any{"env": map[string]any{"PFM_T_OVERLAY": "theirs"}},
					},
				}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			words := strings.Fields(run)
			if !slices.Contains(words, "CODEX_HOME='/jail/codex/9'") {
				t.Fatalf("codexRun carries no CODEX_HOME, so it did not build the env: %q", run)
			}
			var got []string
			for _, word := range words {
				if strings.HasPrefix(word, "PLUGIN_LOG_DIR=") {
					got = append(got, word)
				}
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("codexRun PLUGIN_LOG_DIR = %q, want %q (run %q)", got, test.want, run)
			}
			if !strings.Contains(run, " -u PFM_T_OVERLAY ") || strings.Contains(run, "PFM_T_OWN") {
				t.Errorf("codexRun must drop the overlay's PFM_T_OVERLAY and nothing of the user's: %q", run)
			}
		})
	}
}

func TestOpenCodeRunIsNotMisroutedToClaude(t *testing.T) {
	run, err := engineRun(Request{Engine: pfmengine.OpenCode})
	if err != nil {
		t.Fatal(err)
	}
	if run != "" {
		t.Fatalf("engineRun(OpenCode)=%q, want an explicit unsupported result", run)
	}
}

func TestRunRefusesOpenCodeBeforeExitingThePane(t *testing.T) {
	tmux := &fakeReloadTmux{}
	_, err := runOnFake(t,
		context.Background(),
		Request{
			Engine: pfmengine.OpenCode, SocketPath: "/tmp/ox-session", Pane: "%7",
			Account: 1, AccountIDs: []int{1}, CWD: "/work",
		},
		Options{SIDDir: t.TempDir(), Delay: -1, Poll: -1, ExitTries: 1},
		tmux, nil, nil,
	)
	if err == nil || err.Error() != "OpenCode does not support in-place reload" || tmux.literal != "" {
		t.Fatalf("OpenCode reload error=%v literal=%q, want refusal before /exit", err, tmux.literal)
	}
}

func TestRunWaitsForExitTextToRenderBeforeSubmitting(t *testing.T) {
	tmux := &delayedExitRenderTmux{}
	_, err := runOnFake(t,
		context.Background(),
		Request{
			Engine: pfmengine.Codex, SocketPath: "/tmp/tmux-1000/probe-reload-render", Pane: "%7",
			SessionID: "019ff700-0000-7000-8000-000000000001", CWD: "/jail/project",
			Account: 1, AccountIDs: []int{1}, CodexHome: "/jail/codex/1",
		},
		Options{SIDDir: t.TempDir(), Delay: -1, Poll: -1, ExitTries: 2},
		tmux,
		nil,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	if tmux.earlySubmitCount != 0 || !tmux.exitRendered || tmux.respawn == "" {
		t.Fatalf(
			"early submits=%d rendered=%t respawn=%q",
			tmux.earlySubmitCount, tmux.exitRendered, tmux.respawn,
		)
	}
}

// deadlineSignal is a context whose deadline passes when the test says so: Err
// is context.DeadlineExceeded from then on, as for a caller whose deadline ran
// out while the code waits, with no timer to wait out.
type deadlineSignal struct {
	context.Context
	passed chan struct{}
	once   sync.Once
}

func newDeadlineSignal(parent context.Context) *deadlineSignal {
	return &deadlineSignal{Context: parent, passed: make(chan struct{})}
}

func (signal *deadlineSignal) pass() { signal.once.Do(func() { close(signal.passed) }) }

func (signal *deadlineSignal) Done() <-chan struct{} { return signal.passed }

func (signal *deadlineSignal) Err() error {
	select {
	case <-signal.passed:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func TestRunRefusesBlindExitWhenTextNeverRenders(t *testing.T) {
	t.Setenv("TMUX_TMPDIR", t.TempDir())
	tmux := &neverExitRenderTmux{}
	fake := clock.NewFake(time.Unix(0, 0))
	caller := newDeadlineSignal(testwait.Context(t))
	type outcome struct{ err error }
	done := make(chan outcome, 1)
	go func() {
		_, err := runOnFake(t,
			caller,
			Request{
				Engine: pfmengine.Codex, SocketPath: filepath.Join(t.TempDir(), "fake-codex-socket"), Pane: "%7",
				SessionID: "019ff700-0000-7000-8000-000000000001", CWD: "/jail/project",
				Account: 1, AccountIDs: []int{1}, CodexHome: "/jail/codex/1",
			},
			Options{SIDDir: t.TempDir(), Delay: -1, Poll: -1, ExitTries: 1, Clock: fake},
			tmux,
			nil,
			nil,
		)
		done <- outcome{err}
	}()
	// The run is parked on its next look at the composer: /exit is typed and
	// has not rendered, so the caller's deadline now passes.
	testwait.Until(t, "the run to wait for /exit to render", func() (bool, string) {
		select {
		case result := <-done:
			done <- result
			return true, "the run returned"
		default:
		}
		return fake.Pending() > 0, fake.String()
	})
	caller.pass()
	result, _ := testwait.Receive(t, "the run to return after the deadline", done)
	err := result.err
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("never-rendered /exit error=%v, want context deadline while waiting for visible text", err)
	}
	if tmux.literal != "/exit" {
		t.Fatalf("the run never typed /exit before its caller's deadline: literal=%q", tmux.literal)
	}
	if tmux.enterCount != 0 || tmux.respawn != "" {
		t.Fatalf("blind exit mutation: enters=%d respawn=%q", tmux.enterCount, tmux.respawn)
	}
}

func TestRunWaitsForTheRebornPromptBeforeCheckingClaudeAndSubmittingThen(t *testing.T) {
	tmux := &delayedThenTmux{}
	_, err := runOnFake(t,
		context.Background(),
		Request{
			Engine:     pfmengine.Claude,
			SocketPath: "/tmp/tmux-1000/probe-reload-then",
			Pane:       "%7",
			SessionID:  "11111111-1111-4111-8111-111111111111",
			CWD:        "/jail/project",
			Account:    1,
			AccountIDs: []int{1},
			Cache1H:    true,
			Then:       "continue the task",
		},
		Options{
			SIDDir:    t.TempDir(),
			Delay:     -1,
			Poll:      -1,
			ExitTries: 2,
			ThenTries: 2,
		},
		tmux,
		promptReadyProc{tmux: tmux},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !tmux.ready || !tmux.submitted {
		t.Fatalf("ready=%t submitted=%t", tmux.ready, tmux.submitted)
	}
	if len(tmux.displays) != 0 {
		t.Fatalf("successful --then displayed a failure: %q", tmux.displays)
	}
}

// The worker is spawned from inside the chat's own turn. A /exit typed while
// that turn is still rendering lands in the composer as a draft the harness
// never submits, and the pane then holds every queued prompt behind it — the
// six-hour stall. So /exit is typed only once the pane has been idle twice.
func TestRunWaitsForTheCallerTurnToEndBeforeTypingExit(t *testing.T) {
	tmux := &busyThenIdleTmux{busyCaptures: 3, typedAfter: -1}
	_, err := runOnFake(t,
		context.Background(),
		reloadIdleWaitRequest("/tmp/tmux-1000/probe-reload-idle"),
		Options{SIDDir: t.TempDir(), Delay: -1, Poll: -1, ExitTries: 2, IdleTries: 10},
		tmux,
		nil,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	if tmux.typedAfter <= tmux.busyCaptures || tmux.respawn == "" {
		t.Fatalf(
			"/exit typed after %d captures with the first %d busy (want typed only once idle); respawn=%q",
			tmux.typedAfter, tmux.busyCaptures, tmux.respawn,
		)
	}
}

// A mid-turn /pfm:reload used to hold /exit with the wait logged only to the
// worker's own stderr; the pane itself must announce the wait, then the reboot.
func TestRunAnnouncesTheHoldAndTheRebootOnThePane(t *testing.T) {
	tmux := &busyThenIdleTmux{busyCaptures: 3, typedAfter: -1}
	options := Options{SIDDir: t.TempDir(), Delay: -1, Poll: -1, ExitTries: 2, IdleTries: 10}
	_, err := runOnFake(t,
		context.Background(), reloadIdleWaitRequest("/tmp/tmux-1000/probe-reload-announce"), options, tmux, nil, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	wantWaiting := "pfm chat reload: waiting for this turn to end, then rebooting this chat"
	wantRebooting := "pfm chat reload: rebooting now"
	if len(tmux.displays) != 2 || tmux.displays[0] != wantWaiting || tmux.displays[1] != wantRebooting {
		t.Fatalf("pane displays=%#v, want [%q, %q]", tmux.displays, wantWaiting, wantRebooting)
	}
}

func TestRunRefusesToTypeExitIntoAChatThatStaysBusy(t *testing.T) {
	tmux := &busyThenIdleTmux{busyCaptures: 1 << 30, typedAfter: -1}
	_, err := runOnFake(t,
		context.Background(),
		reloadIdleWaitRequest("/tmp/tmux-1000/probe-reload-busy"),
		Options{SIDDir: t.TempDir(), Delay: -1, Poll: -1, ExitTries: 2, IdleTries: 3},
		tmux,
		nil,
		nil,
	)
	if err == nil || !strings.Contains(err.Error(), "still busy") {
		t.Fatalf("always-busy chat error=%v, want a 'still busy' refusal", err)
	}
	if tmux.literal != "" || tmux.typedAfter != -1 || tmux.respawn != "" {
		t.Fatalf(
			"a busy chat was touched: literal=%q typedAfter=%d respawn=%q",
			tmux.literal,
			tmux.typedAfter,
			tmux.respawn,
		)
	}
}

// A refused /exit must not leave its own text behind: the composer is
// cleared with exactly the backspaces the typed text needs, and the error
// says so — "chat left running" alone would hide a poisoned input box.
func TestRunClearsTheTypedExitWhenTheChatDoesNotDie(t *testing.T) {
	tmux := &stuckExitTmux{}
	_, err := runOnFake(t,
		context.Background(),
		reloadIdleWaitRequest("/tmp/tmux-1000/probe-reload-stuck"),
		Options{SIDDir: t.TempDir(), Delay: -1, Poll: -1, ExitTries: 2},
		tmux,
		nil,
		nil,
	)
	if err == nil ||
		err.Error() != "/exit did not complete after 2 polls; chat left running\ncleared the typed /exit from the composer" {
		t.Fatalf("stuck /exit error=%v, want 'did not complete' plus 'cleared the typed /exit'", err)
	}
	backspaces := 0
	for _, key := range tmux.keys {
		if key == "BSpace" {
			backspaces++
		}
	}
	if backspaces != len("/exit") || tmux.literal != "" || tmux.respawn != "" {
		t.Fatalf("composer cleanup: backspaces=%d residue=%q respawn=%q", backspaces, tmux.literal, tmux.respawn)
	}
}

const exitDialog = "   Background work is running\n" +
	"   The following will stop when you exit:\n" +
	"   shell · sleep 25 && echo done\n" +
	"   ❯ 1. Exit and stop tasks\n" +
	"     2. Stay\n" +
	"   Enter to confirm · Esc to cancel\n"

// exitDialogWith is Claude Code's background-work exit dialog listing items.
func exitDialogWith(items ...string) string {
	return "   Background work is running\n   The following will stop when you exit:\n   " +
		strings.Join(items, "\n   ") +
		"\n   ❯ 1. Exit and stop tasks\n     2. Stay\n   Enter to confirm · Esc to cancel\n"
}

// exitDialogTmux is the incident pane: Enter on the typed /exit does not exit,
// it opens Claude Code's background-work confirmation (screen, exitDialog when
// empty) with "Exit and stop tasks" preselected, and only a second Enter — on
// the dialog — kills the chat. With confirms=false the dialog swallows every
// Enter, the way it does once Escape is the only key it still takes.
type exitDialogTmux struct {
	fakeReloadTmux
	confirms bool
	dialog   bool
	screen   string
	keys     []string
}

func (tmux *exitDialogTmux) CaptureScreen(context.Context, pfmcall.Target) (string, error) {
	if tmux.dialog {
		return "Claude\n" + cmp.Or(tmux.screen, exitDialog), nil
	}
	return "Claude\n❯ " + tmux.literal, nil
}

func (tmux *exitDialogTmux) SendKey(_ context.Context, _ pfmcall.Target, key string) error {
	tmux.keys = append(tmux.keys, key)
	switch {
	case key == "Enter" && tmux.dialog && tmux.confirms:
		tmux.dead = true
	case key == "Enter" && tmux.literal == "/exit" && !tmux.dialog:
		tmux.dialog = true
		tmux.literal = ""
	case key == "Escape" && tmux.dialog:
		tmux.dialog = false
	}
	return nil
}

func countKey(keys []string, want string) int {
	count := 0
	for _, key := range keys {
		if key == want {
			count++
		}
	}
	return count
}

// The exit dialog lists what dies with the chat: a sub-agent or a background
// shell refuses the reload — dismissed with Esc, never confirmed, the chat
// left running — unless --force; scheduled tasks alone ride the reboot.
func TestRunAnswersTheBackgroundWorkExitDialog(t *testing.T) {
	const refusedTail = " — the chat is left running; reload again once it finishes, or type /pfm:reload --force in it to stop it"
	const dismissed = "\ndid not confirm the exit dialog; dismissed it (Esc)"
	for _, test := range []struct {
		name, screen, then, want string
		force                    bool
	}{
		{
			name: "sub-agent refuses", screen: exitDialogWith("subagent · map the seams"),
			want: "reload REFUSED — exiting would stop running work: subagent · map the seams" + refusedTail + dismissed,
		},
		{
			name: "background shell refuses", screen: exitDialog,
			want: "reload REFUSED — exiting would stop running work: shell · sleep 25 && echo done" + refusedTail + dismissed,
		},
		{
			name: "refusal discards the then prompt", screen: exitDialogWith("subagent · map the seams"), then: "go on",
			want: "reload REFUSED — exiting would stop running work: subagent · map the seams" + refusedTail +
				"; the --then prompt was discarded, not sent" + dismissed,
		},
		{
			name:   "scheduled tasks alone confirm",
			screen: exitDialogWith("scheduled task · wakes in 5m · heartbeat"),
		},
		{name: "force confirms over a sub-agent", screen: exitDialogWith("subagent · map the seams"), force: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			tmux := &exitDialogTmux{confirms: true, screen: test.screen}
			request := reloadIdleWaitRequest("/tmp/tmux-1000/probe-reload-dialog")
			request.Force, request.Then = test.force, test.then
			var stderr strings.Builder
			_, err := runOnFake(t,
				context.Background(),
				request,
				Options{SIDDir: t.TempDir(), Delay: -1, Poll: -1, ExitTries: 3, ThenTries: 1},
				tmux,
				nil,
				&stderr,
			)
			if test.want != "" {
				if err == nil || err.Error() != test.want {
					t.Fatalf("error=%v\nwant  %s", err, test.want)
				}
				if countKey(tmux.keys, "Enter") != 1 || countKey(tmux.keys, "Escape") != 1 || tmux.dialog ||
					tmux.dead || tmux.respawn != "" {
					t.Fatalf("refusal: keys=%v dialogOpen=%t dead=%t respawn=%q, want one submit Enter, one Esc, "+
						"the dialog closed and the chat running", tmux.keys, tmux.dialog, tmux.dead, tmux.respawn)
				}
				return
			}
			if err != nil {
				t.Fatalf("exit dialog was not confirmed: %v (keys %v)", err, tmux.keys)
			}
			if countKey(tmux.keys, "Enter") != 2 || tmux.respawn == "" {
				t.Fatalf(
					"want one submit Enter plus one confirm Enter, got keys %v respawn=%q",
					tmux.keys,
					tmux.respawn,
				)
			}
		})
	}
}

func TestRunDismissesAnExitDialogThatWillNotConfirm(t *testing.T) {
	tmux := &exitDialogTmux{confirms: false}
	request := reloadIdleWaitRequest("/tmp/tmux-1000/probe-reload-dialog-stuck")
	request.Force = true
	_, err := runOnFake(t,
		context.Background(),
		request,
		Options{SIDDir: t.TempDir(), Delay: -1, Poll: -1, ExitTries: 2},
		tmux,
		nil,
		nil,
	)
	if err == nil || !strings.Contains(err.Error(), "did not complete") ||
		!strings.Contains(err.Error(), "dismissed it") {
		t.Fatalf("stuck dialog error=%v, want 'did not complete' plus 'dismissed it'", err)
	}
	if countKey(tmux.keys, "Escape") != 1 || tmux.dialog || tmux.respawn != "" {
		t.Fatalf("dialog cleanup: keys=%v dialogStillOpen=%t respawn=%q", tmux.keys, tmux.dialog, tmux.respawn)
	}
}
