package chat

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

const (
	openCodeIdlePane = "  Build · claude-sonnet-4-5\n  0 tokens\n┃\n\n" +
		"                                   tab agents  ctrl+p commands    • OpenCode 1.18.18\n"
	openCodeBusyPane = "  Build · claude-sonnet-4-5\n  0 tokens\n┃\n\n" +
		"   ⬝■■■■■■⬝  esc interrupt                  tab agents  ctrl+p commands    • OpenCode 1.18.18\n"
)

// A live chat Inspect cannot judge from a transcript — OpenCode has none at
// all, and a fresh Claude or Codex seat has one with no turn in it — used to
// be reported "working" unconditionally, i.e. an empty prompt described as a
// chat mid-answer. Its own screen is the evidence.
func TestPaneStateDecidesALiveChatInspectCannotJudge(t *testing.T) {
	tests := []struct {
		name    string
		engine  pfmengine.ID
		capture string
		want    string
	}{
		{"opencode idle", pfmengine.OpenCode, openCodeIdlePane, headless.StateIdle},
		{"opencode busy", pfmengine.OpenCode, openCodeBusyPane, headless.StateWorking},
		{"claude idle", pfmengine.Claude, "conversation\n❯ \n", headless.StateIdle},
		{"claude busy", pfmengine.Claude, "thinking\n· 4s · esc to interrupt\n", headless.StateWorking},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := paneState(test.engine, test.capture); got != test.want {
				t.Fatalf("paneState(%s) = %q, want %q", test.engine, got, test.want)
			}
		})
	}
}

func TestNeedsPaneStateOnlyForALiveChatWithNoTranscriptEvidence(t *testing.T) {
	tests := []struct {
		name string
		chat headless.Chat
		last string
		want bool
	}{
		{"live, no path", headless.Chat{Live: true}, "", true},
		{"live, path but no turn", headless.Chat{Live: true, Path: "/t.jsonl"}, "", true},
		{"live, path with a turn", headless.Chat{Live: true, Path: "/t.jsonl"}, "assistant: hi", false},
		{"dead, no path", headless.Chat{}, "", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := needsPaneState(test.chat, headless.Status{Last: test.last})
			if err != nil || got != test.want {
				t.Fatalf("needsPaneState = (%v, %v), want %v", got, err, test.want)
			}
		})
	}
}

// A capture that could not RUN is an error, never a state: "we failed to look"
// must not render as "the chat is idle".
func TestStatusReturnsACaptureFailureAsAnError(t *testing.T) {
	testjail.Fleet(t)
	_, err := statusFromPane(
		context.Background(),
		headless.Chat{Name: "seat", Live: true, Socket: "ox-1-2-3", Pane: "%0", Engine: pfmengine.OpenCode},
		headless.Status{State: headless.StateWorking},
		func(context.Context, string, string) (string, error) {
			return "", errors.New("tmux could not run")
		},
		nil,
	)
	if err == nil || !strings.Contains(err.Error(), "tmux could not run") {
		t.Fatalf("statusFromPane error = %v, want the capture failure named", err)
	}
}

func TestStatusReadsALiveOpenCodeSeatFromItsPane(t *testing.T) {
	testjail.Fleet(t)
	chat := headless.Chat{
		Name: "P:OPENCODE", ID: "ses_live", Live: true,
		Socket: "ox-1-2-3", Pane: "%0", Engine: pfmengine.OpenCode,
	}
	for capture, want := range map[string]string{
		openCodeIdlePane: headless.StateIdle,
		openCodeBusyPane: headless.StateWorking,
	} {
		status, err := statusFromPane(
			context.Background(), chat, headless.Status{State: headless.StateWorking},
			func(_ context.Context, socketPath, target string) (string, error) {
				if !strings.HasSuffix(socketPath, "ox-1-2-3") || target != "%0" {
					return "", errors.New("captured the wrong pane: " + socketPath + " " + target)
				}
				return capture, nil
			},
			nil,
		)
		if err != nil {
			t.Fatalf("statusFromPane: %v", err)
		}
		if status.State != want {
			t.Fatalf("state = %q, want %q for capture %q", status.State, want, capture)
		}
	}
}

func TestPaneTargetPrefersThePaneThenTheSession(t *testing.T) {
	tests := []struct {
		chat headless.Chat
		want string
	}{
		{headless.Chat{Socket: "s", Session: "sess", Pane: "%2"}, "%2"},
		{headless.Chat{Socket: "s", Session: "sess"}, "sess"},
		{headless.Chat{Socket: "s"}, "s"},
	}
	for _, test := range tests {
		if got := PaneTarget(test.chat); got != test.want {
			t.Fatalf("PaneTarget(%+v) = %q, want %q", test.chat, got, test.want)
		}
	}
}

var _ = io.Discard

const (
	claudeTrustPane = "Accessing workspace\n\n ❯ 1. Yes, I trust this folder\n   2. No, exit\n"
	claudePermPane  = "Bash command\n  go test ./...\n Do you want to proceed?\n ❯ 1. Yes\n   2. No\n"
	claudeBusyPane  = "running\n· 4s · esc to interrupt\n"
	// A request the model server refused, retrying with no spinner arm
	// IsBusyFor knows — under an empty composer. Nothing holds it for a human.
	claudeRetryPane = "  ⎿  Compaction armed.\n✻ Waiting for API response · will retry in 2m 21s · check your network\n" +
		"────────\n❯ \n────────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)\n"
)

// pendingToolChat writes a Claude transcript whose newest record is a tool
// call, last touched quiet ago, and returns the live seat reading it.
func pendingToolChat(t *testing.T, last string, quiet time.Duration) headless.Chat {
	t.Helper()
	path := filepath.Join(t.TempDir(), "chat.jsonl")
	body := `{"type":"user","message":{"role":"user","content":"go"}}` + "\n" + last + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(-quiet)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	return headless.Chat{
		Name: "seat", Engine: pfmengine.Claude, Path: path, Live: true,
		Socket: "ox-1-2-3", Pane: "%0",
	}
}

const (
	claudeToolCall      = `{"type":"assistant","timestamp":"2026-01-01T01:00:00Z","message":{"role":"assistant","content":[{"type":"tool_use","name":"Bash","input":{}}]}}`
	claudeAnswerMessage = `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"done"}]}}`
)

// countingCapture serves one screen and counts the reads.
func countingCapture(screen string, calls *int) PaneCapture {
	return func(_ context.Context, socketPath, target string) (string, error) {
		*calls++
		if !strings.HasSuffix(socketPath, "ox-1-2-3") || target != "%0" {
			return "", errors.New("captured the wrong pane: " + socketPath + " " + target)
		}
		return screen, nil
	}
}

// A tool call the transcript has been silent on for longer than a tool
// normally takes is either still running or a dialog holding the seat for its
// human. Only the screen tells them apart: the engine's running-turn footer
// means the tool runs; any other screen is the human's to answer.
func TestInspectSeatReadsTheScreenOfASilentPendingToolCall(t *testing.T) {
	testjail.Fleet(t)
	for _, testCase := range []struct {
		name   string
		screen string
		want   string
		// wantStart is turn_started_at: only a working chat says it.
		wantStart string
	}{
		{"a dialog on screen", claudePermPane, headless.StateBlocked, ""},
		{"a tool still running", claudeBusyPane, headless.StateWorking, "2026-01-01T01:00:00Z"},
		{"a retrying request at an empty composer", claudeRetryPane, headless.StateWorking, "2026-01-01T01:00:00Z"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			chat := pendingToolChat(t, claudeToolCall, 90*time.Second)
			calls := 0
			status, err := InspectSeat(
				context.Background(),
				nil,
				chat,
				time.Now(),
				countingCapture(testCase.screen, &calls),
			)
			if err != nil {
				t.Fatalf("InspectSeat() error = %v", err)
			}
			if status.State != testCase.want || calls != 1 {
				t.Fatalf("state = %q after %d capture(s), want %q after 1", status.State, calls, testCase.want)
			}
			if status.TurnStartedAt != testCase.wantStart {
				t.Fatalf("turn_started_at = %q, want %q", status.TurnStartedAt, testCase.wantStart)
			}
			if status.State == headless.StateBlocked && (status.IdleSeconds != 0 || !status.Alive()) {
				t.Fatalf("blocked status = %#v, want alive with zero idle seconds", status)
			}
		})
	}
}

// A turn mid-stream writes continuously, so a pending tool call quiet for
// under blockedQuietSeconds never costs a capture; nor does a seat that
// answered, or one that is gone.
func TestInspectSeatCapturesOnlyAPendingToolCallQuietPastTheThreshold(t *testing.T) {
	testjail.Fleet(t)
	for _, testCase := range []struct {
		name  string
		last  string
		quiet time.Duration
		live  bool
		want  string
	}{
		{"quiet under the threshold", claudeToolCall, time.Second, true, headless.StateWorking},
		{"an idle seat", claudeAnswerMessage, 90 * time.Second, true, headless.StateIdle},
		{"a dead seat", claudeToolCall, 90 * time.Second, false, headless.StateDead},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			chat := pendingToolChat(t, testCase.last, testCase.quiet)
			chat.Live = testCase.live
			calls := 0
			status, err := InspectSeat(
				context.Background(),
				nil,
				chat,
				time.Now(),
				countingCapture(claudePermPane, &calls),
			)
			if err != nil {
				t.Fatalf("InspectSeat() error = %v", err)
			}
			if calls != 0 || status.State != testCase.want {
				t.Fatalf("state = %q after %d capture(s), want %q after none", status.State, calls, testCase.want)
			}
		})
	}
}

// "We failed to look" is an error, never a state: a pane that could not be
// read must not render a silent pending tool call, or a seat with no
// transcript, as blocked or working. A pane whose tmux server is gone is no
// failure to look: the chat ended after the listing found it, and it is dead.
func TestInspectSeatReadsAGoneServerAsDeadAndEveryOtherCaptureFailureAsAnError(t *testing.T) {
	testjail.Fleet(t)
	gone := fmt.Errorf(
		"capture pane %%0: %w: exit status 1: error connecting to /t/ox-1-2-3 (No such file or directory)",
		gather.ErrServerGone,
	)
	transcriptless := headless.Chat{Name: "seat", Engine: pfmengine.Claude, Live: true, Socket: "ox-1-2-3", Pane: "%0"}
	for _, tc := range []struct {
		name    string
		chat    headless.Chat
		failure error
		wantErr string
	}{
		{"a silent pending tool call on a gone server", pendingToolChat(t, claudeToolCall, 90*time.Second), gone, ""},
		{"a transcriptless seat on a gone server", transcriptless, gone, ""},
		{
			"a silent pending tool call whose capture failed", pendingToolChat(t, claudeToolCall, 90*time.Second),
			errors.New("tmux could not run"), "tmux could not run",
		},
		{
			"a transcriptless seat whose capture failed", transcriptless,
			errors.New("tmux could not run"), "tmux could not run",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, err := InspectSeat(context.Background(), nil, tc.chat, time.Now(),
				func(context.Context, string, string) (string, error) { return "", tc.failure })
			if tc.wantErr != "" {
				if err == nil || !strings.HasSuffix(err.Error(), ": "+tc.wantErr) {
					t.Fatalf("InspectSeat() = %#v, %v; want the capture failure %q named", status, err, tc.wantErr)
				}
				return
			}
			if err != nil || status.State != headless.StateDead || status.IdleSeconds != 0 || status.Error != "" {
				t.Fatalf("InspectSeat() = %#v, %v; want dead with zero idle seconds and no error", status, err)
			}
		})
	}
}

// A live seat with no transcript whose screen is Claude's folder-trust dialog
// is held for its human, not idle at an empty prompt.
func TestInspectSeatReadsATrustDialogOnATranscriptlessSeatAsBlocked(t *testing.T) {
	testjail.Fleet(t)
	chat := headless.Chat{
		Name: "seat", Engine: pfmengine.Claude, Live: true, Socket: "ox-1-2-3", Pane: "%0",
	}
	calls := 0
	status, err := InspectSeat(context.Background(), nil, chat, time.Now(), countingCapture(claudeTrustPane, &calls))
	if err != nil {
		t.Fatalf("InspectSeat() error = %v", err)
	}
	if status.State != headless.StateBlocked || calls != 1 {
		t.Fatalf("state = %q after %d capture(s), want blocked after 1", status.State, calls)
	}
}

// codexIdlePane is a Codex screen with no running-turn footer.
const codexIdlePane = "\n› Ask Codex to do anything\n\n  gpt-5.5 high · 100% context left\n"

// A Codex rollout holding only task_started has no entry for Last, yet its
// turn record says the turn runs: the screen between two tool calls shows no
// footer, and reading it called a working seat idle. Only a rollout with no
// open turn, or a seat with no transcript evidence, is read from its pane.
func TestInspectSeatKeepsAnOpenCodexTurnWorking(t *testing.T) {
	testjail.Fleet(t)
	for _, testCase := range []struct {
		name      string
		engine    pfmengine.ID
		records   []string
		path      bool
		want      string
		wantCalls int
	}{
		{"codex turn open, only task_started", pfmengine.Codex, []string{codexTaskStarted}, true, headless.StateWorking, 0},
		{"codex turn ended", pfmengine.Codex, []string{codexTaskStarted, codexTaskComplete}, true, headless.StateIdle, 1},
		{"claude at an empty prompt", pfmengine.Claude, nil, true, headless.StateIdle, 1},
		{"opencode with no transcript", pfmengine.OpenCode, nil, false, headless.StateIdle, 1},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			chat := headless.Chat{
				Name: "seat", Engine: testCase.engine, Live: true, Socket: "ox-1-2-3", Pane: "%0",
			}
			if testCase.path {
				chat.Path = filepath.Join(t.TempDir(), "rollout.jsonl")
				body := ""
				if len(testCase.records) > 0 {
					body = strings.Join(testCase.records, "\n") + "\n"
				}
				if err := os.WriteFile(chat.Path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			screen := codexIdlePane
			if testCase.engine == pfmengine.OpenCode {
				screen = openCodeIdlePane
			}
			calls := 0
			status, err := InspectSeat(context.Background(), nil, chat, time.Now(), countingCapture(screen, &calls))
			if err != nil {
				t.Fatalf("InspectSeat() error = %v", err)
			}
			if status.State != testCase.want || calls != testCase.wantCalls {
				t.Fatalf("state = %q after %d capture(s), want %q after %d",
					status.State, calls, testCase.want, testCase.wantCalls)
			}
		})
	}
}

// Native states are the fallback only; an unknown or future state is not idle:
// it keeps the transcript verdict and names itself in state_source.
func TestHerdrStatusNativeFallback(t *testing.T) {
	for _, tc := range []struct {
		state, want, source string
	}{
		{"idle", headless.StateIdle, ""},
		{"done", headless.StateIdle, ""},
		{"working", headless.StateWorking, ""},
		{"blocked", headless.StateBlocked, ""},
		{"unknown", headless.StateWorking, "transcript (Herdr unknown)"},
		{"future", headless.StateWorking, "transcript (Herdr future)"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			socket := herdrStatusSocket(t, fmt.Sprintf(`{"agent":{"pane_id":"w6:p3","agent_status":%q}}`, tc.state))
			got, err := InspectSeat(
				context.Background(),
				nil,
				headless.Chat{Backend: "herdr", Socket: socket, Pane: "w6:p3", Engine: pfmengine.Claude, Live: true},
				time.Now(),
				nil,
			)
			if err != nil || got.State != tc.want || got.StateSource != tc.source {
				t.Fatalf("status=%+v, %v; want %s from %q", got, err, tc.want, tc.source)
			}
		})
	}
	t.Run("unreachable", func(t *testing.T) {
		_, err := InspectSeat(
			context.Background(),
			nil,
			headless.Chat{Backend: "herdr", Socket: filepath.Join(t.TempDir(), "dead.sock"), Pane: "w6:p3", Live: true},
			time.Now(),
			nil,
		)
		if err == nil {
			t.Fatal("unreachable returned no error")
		}
	})
}

func herdrStatusSocket(t *testing.T, result string, panes ...string) string {
	t.Helper()
	return herdrStatusSocketReplies(t, func() string { return result }, panes...)
}

func herdrStatusSocketReplies(t *testing.T, result func() string, panes ...string) string {
	t.Helper()
	t.Setenv("PFM_STATE_DB", filepath.Join(t.TempDir(), "state.db"))
	t.Setenv("PFM_PROC_ROOT", t.TempDir())
	pane := "w6:p3"
	if len(panes) != 0 {
		pane = panes[0]
	}
	socket := filepath.Join(testjail.ShortRoot(t), "herdr.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
	})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			func() {
				defer func() { _ = conn.Close() }()
				var request struct {
					ID     string `json:"id"`
					Method string `json:"method"`
				}
				if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&request); err != nil {
					return
				}
				body := result()
				if proof, _, ok := nativeChatProof(nativeChatRequest{Method: request.Method}, pane); ok {
					raw, err := json.Marshal(proof)
					if err != nil {
						t.Error(err)
						return
					}
					body = string(raw)
				}
				response := fmt.Sprintf(`{"id":%q,"ok":true,"result":%s}`+"\n", request.ID, body)
				_, _ = io.WriteString(conn, response)
			}()
		}
	}()
	_, db, seat := nativeChatSeat(t, socket, "live")
	seat.HerdrPane, seat.HerdrWorkspace = pane, strings.Split(pane, ":")[0]
	if len(panes) > 1 {
		seat.Engine = panes[1]
	}
	_ = nativeChatHost(t, db, seat, true)
	return socket
}

func TestHerdrStatusRequiresDurableOwnership(t *testing.T) {
	testjail.Fleet(t)
	socket := nativeChatSocket(t, func(nativeChatRequest) (any, string) {
		return json.RawMessage(`{"agent":{"pane_id":"w6:p3","agent_status":"idle"}}`), ""
	})
	_, err := statusFromHerdr(
		context.Background(),
		nil,
		headless.Chat{Backend: "herdr", Socket: socket, Pane: "w6:p3", Engine: pfmengine.Claude},
		headless.Status{},
	)
	if err == nil || !strings.Contains(err.Error(), "ownership unproved") {
		t.Fatalf("status without owner=%v; want explicit ownership unproved", err)
	}
}
