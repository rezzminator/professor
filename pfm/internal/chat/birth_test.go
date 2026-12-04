package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/place"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func TestBirthBackendHonorsRequestBoundary(t *testing.T) {
	failure := errors.New("caller read failed")
	for _, tc := range []struct {
		name     string
		identity resolve.Identity
		err      error
		backend  string
	}{
		{name: "outside", err: resolve.ErrNotInChat, backend: "tmux"},
		{name: "tmux", identity: resolve.Identity{Backend: "tmux"}, backend: "tmux"},
		{name: "native", identity: resolve.Identity{Backend: "herdr", SocketPath: "/h/herdr.sock", Pane: "wC:p24", HerdrWorkspace: "wC"}, backend: "herdr"},
		{name: "failed read", err: failure, backend: "tmux"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, recorder := obs.Test(t)
			ctx = WithCaller(ctx, "mcp.new", tc.identity, tc.err)
			// No Herdr server answers: a caller outside Herdr is hosted in tmux.
			down := func(context.Context, string) error { return herdr.ErrServerDown }
			ctx = WithHerdrServer(ctx, spawn.HerdrServer{Socket: "/env/herdr.sock", Up: down})
			choice, err := BirthBackend(ctx, "cli.new", "auto")
			if err != nil || choice.Backend != tc.backend {
				t.Fatalf("choice=%+v error=%v", choice, err)
			}
			records := recorder.Records()
			if len(records) != 1 {
				t.Fatalf("placement logs=%+v", records)
			}
			if door, _ := records[0].Field("door"); door != "mcp.new" {
				t.Fatalf("door=%v", door)
			}
		})
	}
}

func TestBirthHerdrAwaitsTranscriptAndAttachesNativePane(t *testing.T) {
	for _, mode := range []string{"await", "attach", "cancel", "timeout", "raw", "codex-prompt", "codex-dash-prompt", "trust", "stale-trust", "stale-trust-working"} {
		t.Run(mode, func(t *testing.T) {
			root := testjail.Fleet(t)
			const id = "ad8c2104-88c4-43df-86a9-cd7126949b44"
			if mode != "trust" {
				seedClaudeChat(t, root, id, assistantSaid("native answer"))
			}
			values, err := paths.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			// Index before birth; native awaiting must consume transcript evidence.
			if _, err := Rows(context.Background(), io.Discard, &config.Runtime{Paths: values}); err != nil {
				t.Fatal(err)
			}
			binary := filepath.Join(values.Home, "native-engine")
			if err := testjail.WriteExecutableNeverRun(binary, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			focused := make(chan string, 2)
			socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
				switch req.Method {
				case "ping":
					return map[string]any{"type": "pong", "protocol": 22, "version": "fixture"}, ""
				case "pane.get":
					var pane string
					_ = json.Unmarshal(req.Params["pane_id"], &pane)
					return testjail.HerdrPaneInfo(pane), ""
				case "pane.list":
					return map[string]any{
						"type":  "pane_list",
						"panes": []any{testjail.HerdrPaneInfo("w6:p9")["pane"]},
					}, ""
				case "pane.process_info":
					var pane string
					_ = json.Unmarshal(req.Params["pane_id"], &pane)
					return map[string]any{
						"type": "pane_process_info",
						"process_info": map[string]any{
							"pane_id":              pane,
							"shell_pid":            41,
							"foreground_processes": []any{map[string]any{"pid": os.Getpid()}},
						},
					}, ""
				case "pane.read":
					screen := "❯ "
					if mode == "trust" ||
						strings.HasPrefix(mode, "stale-trust") && string(req.Params["source"]) == `"recent"` {
						screen = unnumberedTrustCapture(t)
					} else if mode == "stale-trust-working" {
						screen = "Working (1s · 2 tokens)"
					}
					return map[string]any{
						"type": "pane_read",
						"read": map[string]any{
							"pane_id":      "w6:p9",
							"workspace_id": "w6",
							"text":         screen,
							"truncated":    false,
						},
					}, ""
				case "layout.apply":
					db := fleetdb.OpenSharedState(context.Background(), values)
					seats, err := db.Seats(context.Background())
					if err != nil || len(seats) != 1 {
						t.Errorf("birth seats=%v err=%v", seats, err)
						return nil, "fixture_seats"
					}
					seat := nativeChatHost(t, db, seats[0], true)
					seat.HerdrTerminalID = "fixture-w6:p9"
					if err := db.PutSeat(context.Background(), seat); err != nil {
						t.Error(err)
					}
					if err := db.Close(); err != nil {
						t.Error(err)
					}
					return map[string]any{
						"layout": map[string]any{
							"workspace_id": "w6",
							"root":         map[string]any{"type": "pane", "pane_id": "w6:p9"},
						},
					}, ""
				case "agent.focus":
					focused <- "w6:p9"
					return map[string]any{"type": "pane_focused", "pane_id": "w6:p9"}, ""
				default:
					return nil, "unexpected_method"
				}
			})
			t.Setenv("HERDR_ENV", "1")
			t.Setenv("HERDR_SOCKET_PATH", socket)
			t.Setenv("HERDR_PANE_ID", "w6:p3")
			t.Setenv("TMUX", "")
			ctx, cancel := context.WithCancel(testwait.Context(t))
			defer cancel()
			if mode == "cancel" {
				cancel()
			}
			plan := action.HeadlessPlan{
				SeatRun: &fleetdb.SeatRun{Binary: binary, CWD: values.Home},
				Record:  &fleetdb.Launch{Engine: pfmengine.Claude, SessionID: id},
			}
			prompt := "hello"
			if mode == "codex-dash-prompt" {
				prompt = "--help me"
			}
			if mode == "raw" || strings.HasPrefix(mode, "codex-") {
				plan.Engine = pfmengine.OpenCode
				if strings.HasPrefix(mode, "codex-") {
					plan.Engine = pfmengine.Codex
				}
				plan.Record = nil
			}
			var stdout, stderr bytes.Buffer
			// The await's patience runs on a fake clock Drive advances, so the
			// trust, timeout and settle modes count polls, never host speed.
			fake := clock.NewFake(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
			options := headless.AwaitOptions{Clock: fake}
			if mode == "trust" {
				options.Timeout = 100 * time.Millisecond
				options.Poll = time.Millisecond
			}
			if mode == "timeout" {
				options.Timeout = time.Nanosecond
			}
			if strings.HasPrefix(mode, "stale-trust") {
				options.Poll, options.Settle = time.Millisecond, time.Millisecond
			}
			var born fleetdb.Seat
			var code int
			testwait.Drive(t, "native birth to return", fake, func() {
				born, code = BirthHerdr(
					ctx,
					spawn.BackendChoice{
						Backend: "herdr", HerdrSocket: socket, HerdrPane: "w6:p3", HerdrWorkspace: "w6",
						Places: func(context.Context) (*place.Fleet, error) { return &place.Fleet{}, nil },
					},
					plan,
					&config.Runtime{Paths: values},
					"INTEGRATION",
					prompt,
					mode == "await" || mode == "cancel" || mode == "timeout" || mode == "trust" ||
						strings.HasPrefix(mode, "stale-trust"),
					mode == "attach",
					&stdout,
					&stderr,
					options,
				)
			})
			if mode == "trust" {
				if born.SeatID == "" || code != 6 || !strings.Contains(stderr.String(), "folder-trust dialog") ||
					!strings.Contains(stderr.String(), "w6:p9") {
					t.Fatalf("native trust birth seat=%q exit=%d err=%q", born.SeatID, code, stderr.String())
				}
				return
			}
			if mode == "timeout" {
				if code != 5 || !strings.Contains(stderr.String(), "did not answer in time") {
					t.Fatalf("await timeout code=%d err=%q", code, stderr.String())
				}
				return
			}
			if mode == "cancel" {
				if code == 0 {
					t.Fatal("canceled native birth reported success")
				}
				return
			}
			if born.SeatID == "" || code != 0 {
				t.Fatalf("birth seat=%q code=%d out=%q err=%q", born.SeatID, code, stdout.String(), stderr.String())
			}
			if strings.HasPrefix(mode, "codex-") {
				state := fleetdb.OpenSharedState(ctx, values)
				seats, err := state.Seats(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if len(seats) != 1 {
					t.Fatalf("native seats = %+v", seats)
				}
				recipe, err := state.ReadSeatRun(seats[0].SeatID)
				if closeErr := state.Close(); closeErr != nil {
					t.Fatal(closeErr)
				}
				if err != nil || len(recipe.Args) != 2 || recipe.Args[0] != "--" || recipe.Args[1] != prompt {
					t.Fatalf("native Codex prompt lacks option boundary: args=%q err=%v", recipe.Args, err)
				}
				// Once a transcript exists, restore resumes it without replaying
				// the initial prompt or interpreting its dash-led text as flags.
				recipe, err = resumeNativeRun(
					recipe,
					fleetdb.Seat{Engine: string(pfmengine.Codex), SessionID: id},
					config.Config{}, io.Discard,
				)
				if err != nil || len(recipe.Args) != 2 || recipe.Args[0] != "resume" || recipe.Args[1] != id {
					t.Fatalf("native Codex restore retained prompt as options: args=%q err=%v", recipe.Args, err)
				}
			}
			if mode == "raw" && !strings.HasPrefix(stdout.String(), string(pfmengine.OpenCode)+"\t") {
				t.Fatalf("raw native engine=%q", stdout.String())
			}
			if (mode == "await" || strings.HasPrefix(mode, "stale-trust")) && stdout.String() != "native answer\n" {
				t.Fatalf("await stdout=%q want only answer", stdout.String())
			}
			if mode == "attach" && (len(focused) != 1 || <-focused != "w6:p9") {
				t.Fatal("native attach did not focus new pane")
			}
		})
	}
}

// A native launch owns a pane before Claude creates a transcript. The same
// persisted seat can be live or positively retired.
func TestNativeBirthAwaitReportsTrustBeforeTranscript(t *testing.T) {
	for _, state := range []string{"live", "dead", "bind-race", "quoted", "selected-trust", "unnumbered", "unnumbered-quoted"} {
		t.Run(state, func(t *testing.T) {
			testjail.Fleet(t)
			var db *fleetdb.Store
			var seat fleetdb.Seat
			var runtime config.Runtime
			raced := false
			socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
				switch req.Method {
				case "pane.list":
					return map[string]any{
						"type":  "pane_list",
						"panes": []any{testjail.HerdrPaneInfo("w6:p3")["pane"]},
					}, ""
				case "pane.process_info":
					if state == "bind-race" && !raced {
						raced = true
						// The seat-host publishes the same birth while await is
						// proving it; its CAS must be retried, not called dead.
						next := seat
						if err := gather.StampHerdrHost(
							gather.NewProcFS(runtime.Paths.ProcRoot), &next, 42,
						); err != nil {
							t.Error(err)
						}
						if err := db.UpdateSeat(context.Background(), seat, next); err != nil {
							t.Error(err)
						}
					}
					return map[string]any{
						"type":         "pane_process_info",
						"process_info": map[string]any{"pane_id": "w6:p3", "shell_pid": 41},
					}, ""
				case "pane.read":
					screen := "Quick safety check\nYes, I trust this folder\nNo, exit"
					switch state {
					case "quoted":
						screen += "\n────────\n❯ \n────────"
					case "unnumbered":
						screen = unnumberedTrustCapture(t)
					case "unnumbered-quoted":
						screen = unnumberedTrustCapture(t) + "\n────────\n❯ \n────────"
					case "selected-trust":
						screen = "Quick safety check\n❯ 1. Yes, I trust this folder\n  2. No, exit"
					}
					return map[string]any{
						"type": "pane_read",
						"read": map[string]any{
							"pane_id":      "w6:p3",
							"workspace_id": "w6",
							"text":         screen,
							"truncated":    false,
						},
					}, ""
				default:
					return nil, "unexpected_method"
				}
			})
			runtime, db, seat = nativeChatSeat(t, socket, "live")
			seat = nativeChatHost(t, db, seat, state != "dead")
			fake := clock.NewFake(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
			var turn headless.Turn
			var err error
			testwait.Drive(t, "native await to report the trust state", fake, func() {
				turn, err = headless.Await(testwait.Context(t), func(ctx context.Context) (headless.Chat, bool, error) {
					return nativeBirthTarget(ctx, seat, &runtime)
				}, headless.AwaitOptions{
					Grace: time.Nanosecond, Timeout: 50 * time.Millisecond, Poll: time.Millisecond, Clock: fake,
				})
			})
			if state == "quoted" || state == "unnumbered-quoted" {
				if !errors.Is(err, headless.ErrAwaitTimeout) || turn.State == headless.StateBlocked {
					t.Fatalf("trust quotes above composer state=%q error=%v, want live timeout", turn.State, err)
				}
				return
			}
			if state == "dead" {
				if !errors.Is(err, headless.ErrChatGone) {
					t.Fatalf("retired seat error=%v, want gone", err)
				}
				return
			}
			if err == nil || errors.Is(err, headless.ErrChatGone) || turn.State != headless.StateBlocked {
				t.Fatalf("live trust seat state=%q error=%v, want blocked, never gone", turn.State, err)
			}
			for _, text := range []string{"folder-trust dialog", "w6:p3", "alive", "open", "trusted directory"} {
				if !strings.Contains(err.Error(), text) {
					t.Errorf("trust refusal=%q, missing %q", err, text)
				}
			}
		})
	}
}

func unnumberedTrustCapture(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile("../engine/testdata/claude-trust-unnumbered.txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
