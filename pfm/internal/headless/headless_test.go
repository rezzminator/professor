package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func writeChat(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "chat.jsonl")
	if err := os.WriteFile(
		path,
		[]byte(strings.Join(lines, "\n")+"\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	return path
}

func userLine(text string) string {
	return `{"type":"user","message":{"role":"user","content":"` + text + `"}}`
}

func assistantLine(text string) string {
	return `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"` +
		text + `"}]}}`
}

func toolLine(tool string) string {
	return `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"` +
		tool + `","input":{}}]}}`
}

// TestStateComesFromTheTranscriptNotAClock is the working/idle rule: a chat
// owes an answer until the assistant speaks, however long its tool runs go
// without writing anything. A timer would call that silence "idle" and a
// watcher would report work finished that never was.
func TestStateComesFromTheTranscriptNotAClock(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		lines []string
		live  bool
		want  string
		last  string
	}{
		{"answered", []string{userLine("go"), assistantLine("done")}, true, StateIdle, "A done"},
		{"mid tool run", []string{userLine("go"), toolLine("Bash")}, true, StateWorking, "T Bash|{}"},
		{"just asked", []string{userLine("go")}, true, StateWorking, "U go"},
		// A launch prompt is recorded only once its UserPromptSubmit hooks return: until then the
		// transcript holds the session's title alone, a live chat working with no last line.
		{
			"first prompt in its hooks",
			[]string{`{"type":"custom-title","customTitle":"child","sessionId":"s"}`},
			true, StateWorking, "",
		},
		{"server gone", []string{userLine("go"), assistantLine("done")}, false, StateDead, "A done"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			chat := Chat{
				Name:   "seat",
				Engine: "cc",
				Path:   writeChat(t, testCase.lines...),
				Live:   testCase.live,
			}
			status, err := Inspect(context.Background(), chat, time.Now())
			if err != nil {
				t.Fatalf("Inspect() error = %v", err)
			}
			if status.State != testCase.want || status.Last != testCase.last {
				t.Fatalf("state, last = %q, %q; want %q, %q (%#v)", status.State, status.Last, testCase.want,
					testCase.last, status)
			}
			if status.Alive() != (testCase.want != StateDead) {
				t.Fatalf("Alive() disagrees with state %q", status.State)
			}
		})
	}
}

// TestAMissingChatIsLoud: the one behaviour the whole package exists for.
func TestHandleNamesExactlyOneChat(t *testing.T) {
	for _, row := range []struct {
		name string
		chat Chat
		want string
	}{
		{"its own tmux server", Chat{Name: "a", ID: "id-1", Socket: "cc-1"}, "cc-1"},
		{"no socket, so never the shared name", Chat{Name: "a", ID: "id-1"}, "id-1"},
		{"nothing but a name", Chat{Name: "a"}, "a"},
		{"a Herdr seat", Chat{Name: "a", ID: "id-1", Backend: "herdr", SeatID: "7"}, "seat:7"},
	} {
		if got := row.chat.Handle(); got != row.want {
			t.Errorf("%s: Handle() = %q, want %q", row.name, got, row.want)
		}
	}
}

func TestAMissingChatIsLoud(t *testing.T) {
	status := Missing("ghost")
	if status.State != StateMissing || status.Alive() {
		t.Fatalf("missing status = %#v", status)
	}
	if !strings.Contains(status.Line(), "not-found") {
		t.Fatalf("missing line = %q", status.Line())
	}
}

// TestALiveChatWithNoTranscriptYetIsWorking covers the window between a spawn
// and the engine's first write — a seat that exists but has said nothing.
func TestALiveChatWithNoTranscriptYetIsWorking(t *testing.T) {
	status, err := Inspect(
		context.Background(),
		Chat{Name: "fresh", Engine: "cx", Live: true},
		time.Now(),
	)
	if err != nil {
		t.Fatalf("Inspect() error = %v", err)
	}
	if status.State != StateWorking {
		t.Fatalf("state = %q, want %q", status.State, StateWorking)
	}
}

func TestALiveChatWithPendingTranscriptPathIsWorking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout-not-created-yet.jsonl")
	status, err := Inspect(
		context.Background(),
		Chat{Name: "fresh", Engine: "cx", Path: path, Live: true},
		time.Now(),
	)
	if err != nil {
		t.Fatalf("Inspect() error = %v", err)
	}
	if status.State != StateWorking {
		t.Fatalf("state = %q, want %q", status.State, StateWorking)
	}
}

func TestDeadChatTranscriptReadFailureIsNotRenderedAsAbsence(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "missing-transcript.jsonl")
	if err := os.Symlink(filepath.Join(directory, "does-not-exist.jsonl"), path); err != nil {
		t.Fatal(err)
	}
	status, err := Inspect(
		context.Background(),
		Chat{Name: "broken", Engine: "cc", Path: path, Live: false},
		time.Now(),
	)
	if err == nil {
		t.Fatalf("unreadable transcript returned nil error and state %q", status.State)
	}
}

// Idle age counts from the last turn row; the transcript's mtime stands in
// only where no row is stamped, and alone dates the quiet time.
func TestIdleSecondsComeFromTheLastTurnElseTheMtime(t *testing.T) {
	now := time.Now()
	stamped := `{"type":"assistant","timestamp":"` + now.Add(-time.Hour).UTC().Format(time.RFC3339Nano) +
		`","message":{"role":"assistant","content":[{"type":"text","text":"done"}]}}`
	for _, testCase := range []struct {
		name     string
		lines    []string
		wantIdle int64
	}{
		{"stamped turn under bookkeeping", []string{stamped, `{"type":"mode","mode":"normal"}`}, 3600},
		{"no stamp", []string{userLine("go"), assistantLine("done")}, 90},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			path := writeChat(t, testCase.lines...)
			stamp := now.Add(-90 * time.Second)
			if err := os.Chtimes(path, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			status, err := Inspect(context.Background(), Chat{Name: "seat", Engine: "cc", Path: path, Live: true}, now)
			if err != nil {
				t.Fatal(err)
			}
			if status.IdleSeconds != testCase.wantIdle || status.QuietSeconds != 90 {
				t.Fatalf("idle = %d quiet = %d, want %d and 90 (%s)",
					status.IdleSeconds, status.QuietSeconds, testCase.wantIdle, path)
			}
		})
	}
}

// TestStreamFilterWithMargin is the requested grep -C contract: the
// matching line PLUS N lines either side, with non-adjacent hits separated.
func TestStreamFilterWithMargin(t *testing.T) {
	path := writeChat(t,
		assistantLine("one"),
		assistantLine("two"),
		assistantLine("three"),
		assistantLine("DONE here"),
		assistantLine("four"),
		assistantLine("five"),
		assistantLine("six"),
	)
	var out bytes.Buffer
	err := Stream(context.Background(), path, "cc", StreamOptions{
		Filter:    regexp.MustCompile("DONE"),
		Margin:    2,
		FromStart: true,
		Follow:    false,
	}, &out)
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	want := []string{
		"A two",
		"A three",
		"A DONE here",
		"A four",
		"A five",
	}
	got := strings.Split(strings.TrimSpace(out.String()), "\n")
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("filtered stream\n got: %v\nwant: %v", got, want)
	}
}

// A line that is not JSON is shown as written, marked "?", never dropped.
func TestStreamWithoutAFilterPrintsEverything(t *testing.T) {
	path := writeChat(t, userLine("go"), `{"type":"assistant","message":`, toolLine("Bash"), assistantLine("done"))
	var out bytes.Buffer
	if err := Stream(context.Background(), path, "cc", StreamOptions{
		FromStart: true,
		Follow:    false,
	}, &out); err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	want := "U go\n? {\"type\":\"assistant\",\"message\":\nT Bash|{}\nA done\n"
	if out.String() != want {
		t.Fatalf("stream = %q, want %q", out.String(), want)
	}
}

// TestStreamFollowEndsWhenTheChatDies is the "dead is not quiet" rule for the
// streaming path: the follow must return, not hang forever on a file nobody
// will ever write to again.
func TestStreamFollowEndsWhenTheChatDies(t *testing.T) {
	path := writeChat(t, assistantLine("done"))
	var out bytes.Buffer
	err := Stream(context.Background(), path, "cc", StreamOptions{
		FromStart: true,
		Follow:    true,
		Poll:      time.Millisecond,
		Alive:     func() bool { return false },
	}, &out)
	if err != ErrChatGone {
		t.Fatalf("Stream() error = %v, want ErrChatGone", err)
	}
	if !strings.Contains(out.String(), "A done") {
		t.Fatalf("stream lost what it had already read: %q", out.String())
	}
}

// An initial liveness check must not hide the transcript of an exited chat.
// Only a follow reports death, after draining; trust and probe errors still
// refuse before any transcript is emitted. A follow retries a failed lookup
// and ends on it only after UnreadablePolls in a row.
func TestStreamCheckPreservesExitedTranscript(t *testing.T) {
	probeErr := errors.New("pane read failed")
	for _, tc := range []struct {
		name   string
		follow bool
		checks []error // one per call; the last repeats
		want   error
		output string
	}{
		{name: "replay exited chat", checks: []error{ErrChatGone}, output: "A done\n"},
		{name: "follow exited chat", follow: true, checks: []error{ErrChatGone}, want: ErrChatGone, output: "A done\n"},
		{name: "trust blocked", checks: []error{ErrTrustDialog}, want: ErrTrustDialog},
		{name: "probe failed", checks: []error{probeErr}, want: probeErr},
		{
			name: "follow outlasts failed lookups", follow: true,
			checks: []error{nil, probeErr, probeErr, nil, probeErr, probeErr, ErrChatGone}, want: ErrChatGone, output: "A done\n",
		},
		{
			name: "follow ends after UnreadablePolls failed lookups", follow: true,
			checks: []error{nil, probeErr, probeErr, probeErr}, want: probeErr, output: "A done\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeChat(t, assistantLine("done"))
			var out bytes.Buffer
			calls := 0
			fake := clock.NewFake(clock.Wall())
			var err error
			// Every wait on fake is the follow's pause between two looks, and each look's
			// answer is scripted: the pauses pass as the follow parks on them.
			testwait.Drive(t, "the stream to end", fake, func() {
				err = Stream(testwait.Context(t), path, "cc", StreamOptions{
					FromStart: true,
					Follow:    tc.follow,
					Poll:      time.Millisecond,
					Clock:     fake,
					Check: func() error {
						check := tc.checks[min(calls, len(tc.checks)-1)]
						calls++
						return check
					},
				}, &out)
			})
			if !errors.Is(err, tc.want) || out.String() != tc.output {
				t.Fatalf("Stream() output=%q error=%v, want output=%q error=%v", out.String(), err, tc.output, tc.want)
			}
		})
	}
}

// TestWatchAnnouncesIdleThenExit drives the watcher through a chat that
// answers and then disappears.
func TestWatchAnnouncesIdleThenExit(t *testing.T) {
	path := writeChat(t, userLine("go"), assistantLine("done"))
	// The seat answers its first polls live, then its server goes away: the
	// fixture counts the watcher's own resolves, so the order is never a pause.
	var resolves atomic.Int64
	idleHooks := 0
	exitHooks := 0
	watcher := Watcher{
		Name: "seat",
		Resolve: func(context.Context) (Chat, bool, error) {
			return Chat{
				Name:   "seat",
				Engine: "cc",
				Path:   path,
				Live:   resolves.Add(1) <= 3,
			}, true, nil
		},
		Clock: newAutoClock(),
	}
	var out bytes.Buffer
	status, err := watcher.Watch(context.Background(), WatchOptions{
		Poll:   time.Millisecond,
		OnIdle: func(Status) error { idleHooks++; return nil },
		OnExit: func(Status) error { exitHooks++; return nil },
	}, &out)
	if err != nil {
		t.Fatalf("Watch() error = %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 ||
		!strings.HasPrefix(lines[0], "IDLE seat idle_seconds=") ||
		lines[1] != "EXIT seat" {
		t.Fatalf("watch output = %q", out.String())
	}
	if idleHooks != 1 || exitHooks != 1 {
		t.Fatalf("hooks fired idle=%d exit=%d, want 1 and 1", idleHooks, exitHooks)
	}
	if status.Alive() {
		t.Fatalf("final status = %#v", status)
	}
}

// TestWatchReportsAChatThatVanishesAsDead separates the two deaths: a chat
// whose server exited (EXIT) from a name that no longer resolves at all
// (DEAD). A monitor must be able to tell them apart.
func TestWatchReportsAChatThatVanishesAsDead(t *testing.T) {
	watcher := Watcher{
		Name: "ghost",
		Resolve: func(context.Context) (Chat, bool, error) {
			return Chat{}, false, nil
		},
		Clock: newAutoClock(),
	}
	var out bytes.Buffer
	status, err := watcher.Watch(context.Background(), WatchOptions{
		Poll: time.Millisecond,
	}, &out)
	if err != nil {
		t.Fatalf("Watch() error = %v", err)
	}
	if strings.TrimSpace(out.String()) != "DEAD ghost" {
		t.Fatalf("watch output = %q", out.String())
	}
	if status.State != StateMissing {
		t.Fatalf("status = %#v", status)
	}
}

// TestWatchOnceStopsAtTheFirstIdle keeps the composable shape honest.
func TestWatchOnceStopsAtTheFirstIdle(t *testing.T) {
	path := writeChat(t, assistantLine("done"))
	watcher := Watcher{
		Name: "seat",
		Resolve: func(context.Context) (Chat, bool, error) {
			return Chat{Name: "seat", Engine: "cc", Path: path, Live: true}, true, nil
		},
		Clock: newAutoClock(),
	}
	var out bytes.Buffer
	status, err := watcher.Watch(context.Background(), WatchOptions{
		Poll: time.Millisecond,
		Once: true,
	}, &out)
	if err != nil {
		t.Fatalf("Watch() error = %v", err)
	}
	if out.String() != "IDLE seat idle_seconds=0\n" || !status.Alive() {
		t.Fatalf("watch output = %q status = %#v", out.String(), status)
	}
}

// TestIdleSecondsStayZeroWhileAToolRuns: idle_seconds is idleness, not silence.
// A chat mid tool run writes nothing for minutes; counting that as idle time
// handed a caller "working, idle 400 s" — two facts that contradict each other,
// and a settle rule keyed on the number alone would have called the work done.
func TestIdleSecondsStayZeroWhileAToolRuns(t *testing.T) {
	path := writeChat(t, userLine("go"), toolLine("Bash"))
	stamp := time.Now().Add(-90 * time.Second)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	status, err := Inspect(
		context.Background(),
		Chat{Name: "seat", Engine: "cc", Path: path, Live: true},
		time.Now(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != StateWorking {
		t.Fatalf("state = %q, want %q", status.State, StateWorking)
	}
	if status.IdleSeconds != 0 {
		t.Fatalf("idle seconds = %d while working, want 0", status.IdleSeconds)
	}
}

func TestIdleSecondsStayZeroWhileANewerClaudeSidechainRuns(t *testing.T) {
	path := writeChat(
		t,
		`{"type":"user","timestamp":"2026-01-01T01:00:00Z","message":{"content":"go"}}`,
		`{"type":"assistant","timestamp":"2026-01-01T01:00:01Z","message":{"role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"waiting"}]}}`,
	)
	sessionID := "session-with-agent"
	sidechainDir := filepath.Join(filepath.Dir(path), sessionID, "subagents")
	if err := os.MkdirAll(sidechainDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sidechain := filepath.Join(sidechainDir, "agent-working.jsonl")
	if err := os.WriteFile(sidechain, []byte(assistantLine("working")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	parentStamp := time.Now().Add(-90 * time.Second)
	sidechainStamp := parentStamp.Add(30 * time.Second)
	if err := os.Chtimes(path, parentStamp, parentStamp); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(sidechain, sidechainStamp, sidechainStamp); err != nil {
		t.Fatal(err)
	}

	status, err := Inspect(context.Background(), Chat{
		Name: "seat", ID: sessionID, Engine: "cc", Path: path, Live: true,
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// The chat's own turn ended: its start is no start of the agent's work.
	if status.State != StateWorking || status.IdleSeconds != 0 || status.TurnStartedAt != "" {
		t.Fatalf("status = %#v, want working with zero idle seconds and no turn start", status)
	}
}

func TestOlderClaudeSidechainKeepsParentIdleVerdict(t *testing.T) {
	path := writeChat(t, userLine("go"), assistantLine("done"))
	sessionID := "session-with-finished-agent"
	sidechainDir := filepath.Join(filepath.Dir(path), sessionID, "subagents")
	if err := os.MkdirAll(sidechainDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sidechain := filepath.Join(sidechainDir, "agent-finished.jsonl")
	if err := os.WriteFile(sidechain, []byte(assistantLine("done")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	parentStamp := time.Now().Add(-60 * time.Second)
	sidechainStamp := parentStamp.Add(-30 * time.Second)
	if err := os.Chtimes(path, parentStamp, parentStamp); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(sidechain, sidechainStamp, sidechainStamp); err != nil {
		t.Fatal(err)
	}

	status, err := Inspect(context.Background(), Chat{
		Name: "seat", ID: sessionID, Engine: "cc", Path: path, Live: true,
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if status.State != StateIdle || status.IdleSeconds < 59 {
		t.Fatalf("status = %#v, want idle from newer parent transcript", status)
	}
}

func TestUnreadableClaudeSidechainDirectoryIsAnInspectError(t *testing.T) {
	path := writeChat(t, userLine("go"), assistantLine("waiting"))
	sessionID := "session-with-unreadable-agents"
	sessionDir := filepath.Join(filepath.Dir(path), sessionID)
	if err := os.MkdirAll(sessionDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessionDir, "subagents"), []byte("not a directory\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	status, err := Inspect(context.Background(), Chat{
		Name: "seat", ID: sessionID, Engine: "cc", Path: path, Live: true,
	}, time.Now())
	if got, want := strings.ReplaceAll(
		fmt.Sprint(err),
		filepath.Dir(path),
		"{dir}",
	), "read Claude sidechain directory {dir}/session-with-unreadable-agents/subagents: open {dir}/session-with-unreadable-agents/subagents: not a directory"; got != want {
		t.Fatalf("Inspect() error = %q, want %q (status %#v)", got, want, status)
	}
}

// codexErrorTurnEnd is the record a Codex turn ends on when the model server
// refuses it: no assistant message, a task_complete carrying the error.
const codexErrorTurnEnd = `{"timestamp":"2026-01-01T00:00:03.000Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-0001","last_agent_message":null,"error":{"message":"Selected model is at capacity. Please try a different model.","codex_error_info":"server_overloaded"},"duration_ms":1000}}`

// claudeAPIErrorLine is the synthetic assistant record Claude Code writes
// when its turn ends on an API error.
const claudeAPIErrorLine = `{"type":"assistant","isApiErrorMessage":true,"error":"server_error","message":{"role":"assistant","model":"<synthetic>","content":[{"type":"text","text":"API Error: 529 Overloaded"}]}}`

// TestATurnThatEndedOnAnErrorIsErrorNotWorking: a seat whose turn the model
// server ended with an error sits at its prompt waiting for its human. Its
// newest SPOKEN record is the tool call the error cut short, and reading that
// as "working, idle 0 s" hid a stopped seat behind healthy activity for as
// long as nobody looked at its screen. Both engines' turn-ending errors read
// as their own state, carry the error kind, and count idle time from the end
// of the turn.
func TestATurnThatEndedOnAnErrorIsErrorNotWorking(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		engine   string
		lines    []string
		wantKind string
		wantLast string
	}{
		{
			name:   "codex task_complete with error after a tool call",
			engine: "cx",
			lines: []string{
				`{"timestamp":"2026-01-01T00:00:00.000Z","type":"event_msg","payload":{"type":"user_message","message":"go"}}`,
				`{"timestamp":"2026-01-01T00:00:01.000Z","type":"response_item","payload":{"type":"custom_tool_call","name":"exec","input":"ls"}}`,
				`{"timestamp":"2026-01-01T00:00:02.000Z","type":"event_msg","payload":{"type":"token_count","info":null}}`,
				codexErrorTurnEnd,
				`{"timestamp":"2026-01-01T00:00:04.000Z","type":"event_msg","payload":{"type":"item_completed","turn_id":"turn-0001","item":{"type":"CommandExecution"}}}`,
			},
			wantKind: "server_overloaded",
			wantLast: "E server_overloaded: Selected model is at capacity. Please try a different model.",
		},
		{
			name:     "claude api error after a tool call",
			engine:   "cc",
			lines:    []string{userLine("go"), toolLine("Bash"), claudeAPIErrorLine},
			wantKind: "server_error",
			wantLast: "E server_error: API Error: 529 Overloaded",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			path := writeChat(t, testCase.lines...)
			// 90 s after the Codex turn's end record; the Claude rows are unstamped.
			now := time.Date(2026, 1, 1, 0, 1, 33, 0, time.UTC)
			stamp := now.Add(-90 * time.Second)
			if err := os.Chtimes(path, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			status, err := Inspect(
				context.Background(),
				Chat{Name: "seat", Engine: pfmengine.ID(testCase.engine), Path: path, Live: true},
				now,
			)
			if err != nil {
				t.Fatalf("Inspect() error = %v", err)
			}
			if status.State != "error" {
				t.Fatalf("state = %q, want %q (%#v)", status.State, "error", status)
			}
			if status.Last != testCase.wantLast {
				t.Fatalf("last = %q, want %q", status.Last, testCase.wantLast)
			}
			if status.IdleSeconds != 90 {
				t.Fatalf("idle seconds = %d, want 90 since the turn ended", status.IdleSeconds)
			}
			if !status.Alive() {
				t.Fatalf("Alive() = false for a seat stopped on an error")
			}
			line := status.Line()
			if !strings.Contains(line, "\terror\tidle=") {
				t.Fatalf("Line() = %q, want the error state", line)
			}
			assertErrorKind(t, status, testCase.wantKind)
		})
	}
}

func assertErrorKind(t *testing.T, status Status, want string) {
	t.Helper()
	if status.State != StateError || status.Error != want {
		t.Fatalf("state/error = %q/%q, want %q/%q", status.State, status.Error, StateError, want)
	}
}

// TestWatchAnnouncesATurnEndedOnAnErrorAsIdleWithItsKind: a watcher waiting
// for a turn to end must not wait forever on one the model server ended; it
// hears the end, and the kind, on the IDLE line its parsers already read.
func TestWatchAnnouncesATurnEndedOnAnErrorAsIdleWithItsKind(t *testing.T) {
	path := writeChat(t, userLine("go"), toolLine("Bash"), claudeAPIErrorLine)
	watcher := Watcher{
		Name: "seat",
		Resolve: func(context.Context) (Chat, bool, error) {
			return Chat{Name: "seat", Engine: "cc", Path: path, Live: true}, true, nil
		},
		Clock: newAutoClock(),
	}
	var out bytes.Buffer
	idleHooks := 0
	status, err := watcher.Watch(context.Background(), WatchOptions{
		Poll:   time.Millisecond,
		Once:   true,
		OnIdle: func(Status) error { idleHooks++; return nil },
	}, &out)
	if err != nil {
		t.Fatalf("Watch() error = %v", err)
	}
	got := regexp.MustCompile(`idle_seconds=\d+`).ReplaceAllString(out.String(), "idle_seconds={n}")
	if got != "IDLE seat idle_seconds={n} error=server_error\n" || idleHooks != 1 || status.State != StateError {
		t.Fatalf("watch output = %q hooks = %d status = %#v", got, idleHooks, status)
	}
}

func TestStatusLostNoteRendering(t *testing.T) {
	for _, note := range []string{"your last message was not answered — re-send it", ""} {
		input := map[string]any{"name": "seat", "state": "lost"}
		if note != "" {
			input["lost_note"] = note
		} else {
			input["state"] = "idle"
		}
		data, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		var status Status
		if err := json.Unmarshal(data, &status); err != nil {
			t.Fatal(err)
		}
		data, err = json.Marshal(status)
		if err != nil {
			t.Fatal(err)
		}
		var output map[string]any
		if err := json.Unmarshal(data, &output); err != nil {
			t.Fatal(err)
		}
		if note != "" {
			if output["lost_note"] != note ||
				status.Line() != "seat\tlost\tidle=0s\t\tyour last message was not answered — re-send it" {
				t.Fatalf("lost note missing: json=%s human=%q", data, status.Line())
			}
		} else if _, present := output["lost_note"]; present {
			t.Fatalf("live status has lost_note: %s", data)
		}
	}
}
