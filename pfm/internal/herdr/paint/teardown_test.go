package paint

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// SessionEnd releases the agent while engine and pane live: that must read apart from a broken agent.
func TestHerdrTabProviderReleasedAgentTeardown(t *testing.T) {
	for _, outcome := range []string{"exit", "closed", "alive", "recovered", "unreadable", "moved-exit", "replaced-pane", "exit-beside-incomplete", "own-pane-incomplete", "alive-after-failed-turn"} {
		t.Run(outcome, func(t *testing.T) {
			t.Setenv("TMUX_TMPDIR", t.TempDir())
			clk := clock.NewFake(time.Now().Add(testwait.HungLimit))
			phase := 0
			socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
				switch req.Method {
				case "pane.list":
					pane := testjail.HerdrPaneInfo("w1:p1")["pane"]
					if phase > 0 && outcome == "moved-exit" {
						pane = testjail.HerdrPaneInfo("w2:p2")["pane"]
						pane.(map[string]any)["terminal_id"] = "fixture-w1:p1"
					}
					if phase > 0 && outcome == "replaced-pane" {
						pane.(map[string]any)["terminal_id"] = "different-terminal"
					}
					panes := []any{pane}
					if phase > 0 && outcome == "exit-beside-incomplete" {
						// Another pane Herdr lists without its identity is skipped alone.
						panes = append(panes, map[string]any{"pane_id": "w1:p9"})
					}
					if phase > 0 && outcome == "own-pane-incomplete" {
						panes = []any{map[string]any{"pane_id": "w1:p1"}}
					}
					if phase > 0 && outcome == "closed" {
						panes = []any{} // Herdr lists no pane as [], never null
					}
					return map[string]any{"type": "pane_list", "panes": panes}, ""
				case "pane.process_info":
					name := "claude"
					if phase > 0 && (outcome == "exit" || outcome == "moved-exit" ||
						outcome == "exit-beside-incomplete" || outcome == "own-pane-incomplete") {
						name = "bash"
					}
					if outcome == "unreadable" {
						return nil, "process_read_failed"
					}
					return map[string]any{"type": "pane_process_info", "process_info": map[string]any{
						"pane_id": func() string {
							if phase > 0 && outcome == "moved-exit" {
								return "w2:p2"
							}
							return "w1:p1"
						}(), "foreground_processes": []any{map[string]any{"pid": 41, "name": name}},
					}}, ""
				default:
					return nil, "unexpected_method"
				}
			})
			dir := t.TempDir()
			// alive-after-failed-turn: last turn failed, and the agent-less pane's screen rests on its error.
			var transcriptPath string
			screen := claudeBusyPane
			if outcome == "alive-after-failed-turn" {
				transcriptPath = filepath.Join(dir, "s1.jsonl")
				failed := `{"type":"assistant","isApiErrorMessage":true,"error":"server_error",` +
					`"message":{"role":"assistant","content":[{"type":"text","text":"API Error: overloaded"}]}}` + "\n"
				must(t, os.WriteFile(transcriptPath, []byte(failed), 0o600))
				screen = "API Error: overloaded\n> \n"
			}
			var warnings bytes.Buffer
			provider := herdrTabProvider{
				clock: clk,
				scan: func(context.Context) (FleetScan, error) {
					return FleetScan{Rows: []compose.Row{
						{
							Backend: "herdr", ID: "s1", Socket: socket, PaneID: "w1:p1", Kind: compose.LiveClaude,
							Path: transcriptPath,
						},
					}}, nil
				},
				views: func(context.Context, headless.Chat, string) ([]herdr.TabDecoration, error) {
					return []herdr.TabDecoration{{Pane: "w1:p1", Terminal: "fixture-w1:p1", Identity: "s1"}}, nil
				},
				inspect: func(context.Context, headless.Chat, time.Time) (headless.Status, error) {
					if phase == 1 && outcome == "recovered" {
						return headless.Status{State: headless.StateIdle}, nil
					}
					// statusFromHerdr's two agent_not_found answers that leave the pane to the painter.
					if outcome == "unreadable" {
						return headless.Status{}, errors.Join(&herdr.Refusal{
							Request: "agent.get pfm-seat",
							Code:    herdr.AgentNotFound,
							Message: "target missing",
						}, errors.New("read Herdr foreground processes of w1:p1: process_read_failed"))
					}
					return headless.Status{State: headless.StateIdle, StateSource: headless.SourceHerdrUntracked}, nil
				},
				// The transcript turn an agent-less pane rests on is read as the painter reads it.
				rest: func(ctx context.Context, chat headless.Chat, now time.Time) (headless.Status, error) {
					return headless.InspectWith(ctx, chat, now, new(transcript.Reader))
				},
				// Past the exit grace, an engine alive in an agent-less pane is read from its own screen.
				screen: func(_ context.Context, chat headless.Chat) (string, error) {
					if chat.Socket != socket || chat.Pane != "w1:p1" || chat.Engine != pfmengine.Claude {
						t.Errorf("screen read of %+v, want claude pane w1:p1 on %s", chat, socket)
					}
					return screen, nil
				},
				mode: func() (string, error) { return "emoji", nil },
				warn: tabIndicatorWarnings{dir: dir, stderr: &warnings},
			}
			for phase = 0; phase < 3; phase++ {
				views := got(provider.tabs(context.Background(), socket, true))(t)
				wantError := outcome == "unreadable" || outcome == "own-pane-incomplete" && phase > 0
				records := got(herdr.RecentErrors(dir, time.Time{}))(t)
				if outcome == "unreadable" && !strings.Contains(warnings.String(), "process_read_failed") {
					t.Fatalf("lost process lookup failure: %s", warnings.String())
				}
				if (len(records) > 0) != wantError {
					t.Fatalf(
						"phase=%d doctor-count=%d warnings=%q wantError=%v",
						phase,
						len(records),
						warnings.String(),
						wantError,
					)
				}
				if phase > 0 && (outcome == "closed" || outcome == "replaced-pane") && len(views) != 0 {
					t.Fatalf("closed pane painted: %+v", views)
				}
				if len(views) > 0 {
					want := "unknown"
					if phase > 0 && (outcome == "exit" || outcome == "moved-exit" ||
						outcome == "exit-beside-incomplete") {
						want = headless.StateDead
					}
					if phase == 1 && outcome == "recovered" {
						want = headless.StateIdle
					}
					if phase > 0 && outcome == "alive" {
						want = headless.StateWorking
					}
					if phase > 0 && outcome == "alive-after-failed-turn" {
						want = headless.StateError
					}
					eq(t, views[0].State, want, "state")
				}
				clk.Advance(6 * time.Second)
			}
		})
	}
}
