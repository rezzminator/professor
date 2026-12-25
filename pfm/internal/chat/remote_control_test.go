package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// Exercise detached replacement with an actual saved pre-knob recipe, including
// a legacy account identity that cannot be resolved anymore.
func TestDetachedLegacyRecipeRemoteControl(t *testing.T) {
	for _, scenario := range []string{"known on", "known off", "unknown"} {
		t.Run(scenario, func(t *testing.T) {
			root := testjail.Fleet(t)
			socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
				switch req.Method {
				case "ping":
					return map[string]any{"type": "pong", "protocol": 22, "version": "fixture"}, ""
				case "pane.list":
					info := testjail.HerdrPaneInfo("w6:p9")["pane"].(map[string]any)
					info["terminal_id"] = "fixture-w6:p3"
					return map[string]any{"type": "pane_list", "panes": []any{info}}, ""
				case "pane.get":
					var pane string
					if err := json.Unmarshal(req.Params["pane_id"], &pane); err != nil {
						t.Error(err)
					}
					if pane == "w6:p3" {
						return nil, "pane_not_found"
					}
					return map[string]any{
						"type": "pane_info",
						"pane": map[string]any{"pane_id": pane, "workspace_id": "w6"},
					}, ""
				case "pane.process_info":
					return map[string]any{
						"type": "pane_process_info",
						"process_info": map[string]any{
							"pane_id":              "w6:p9",
							"shell_pid":            41,
							"foreground_processes": []any{map[string]any{"pid": 42, "name": "claude"}},
						},
					}, ""
				case "layout.apply":
					return map[string]any{
						"layout": map[string]any{
							"workspace_id": "w6",
							"root":         map[string]any{"type": "pane", "pane_id": "w6:p9"},
						},
					}, ""
				default:
					return nil, "unexpected_method"
				}
			})
			runtime, db, seat := nativeChatSeat(t, socket, "lost")
			seat = nativeChatHost(t, db, seat, false)
			seedClaudeChat(t, root, seat.SessionID)
			runtime.Config.Accounts[0].Claude.RemoteControl = scenario != "known off"
			run := staleClaudeRun(runtime.Paths.Home, "--resume", seat.SessionID, "--remote-control", "stale name")
			if scenario == "unknown" {
				run.Env = nil
			}
			if err := db.WriteSeatRun(seat.SeatID, run); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"HERDR_ENV", "HERDR_SOCKET_PATH", "HERDR_PANE_ID", "TMUX"} {
				t.Setenv(key, "")
			}
			ctx := WithCaller(
				context.Background(),
				"open.herdr",
				resolve.Identity{Backend: "herdr", SocketPath: socket, Pane: "w6:p8", HerdrWorkspace: "w6"},
				nil,
			)
			var warning bytes.Buffer
			result, err := detachedNative(ctx, seat, &warning, runtime)
			if scenario == "unknown" {
				want := `chat "INTEGRATION": its launch cannot be rendered from the current config: ` +
					"its saved launch names no claude account directory"
				if _, found, seatErr := db.Seat(ctx, seat.SeatID); err == nil || err.Error() != want ||
					seatErr != nil || !found {
					t.Fatalf("detached result=%+v err=%v seat kept=%t (%v), want %q", result, err, found, seatErr, want)
				}
				return
			}
			if err != nil || result.State != "opened" {
				t.Fatalf("detached result=%+v err=%v warning=%s", result, err, warning.String())
			}
			current, found, err := db.SeatBySession(ctx, seat.SessionID)
			if err != nil || !found {
				t.Fatalf("replacement absent: found=%t err=%v", found, err)
			}
			run, err = db.ReadSeatRun(current.SeatID)
			if err != nil {
				t.Fatal(err)
			}
			assertCurrentClaude(t, run, runtime.Paths.Home)
			at := slices.Index(run.Args, "--remote-control")
			want := scenario == "known on"
			if (at >= 0) != want || (want && (at+1 >= len(run.Args) || run.Args[at+1] != seat.Name)) ||
				slices.Contains(run.Args, "--name") {
				t.Fatalf("detached Remote Control policy/rename mismatch: %q", run.Args)
			}
		})
	}
}
