package call

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Native startup may expose an unknown agent before its composer is ready.
// Delivery waits only before input, and a stuck startup still refuses explicitly.
func TestHerdrCallWaitsForNativeBirthReadiness(t *testing.T) {
	for _, stage := range []string{"agent", "composer", "flash", "scrollback", "stuck", "read-failed"} {
		t.Run(stage, func(t *testing.T) {
			t.Setenv("TMUX_TMPDIR", t.TempDir())
			reads := 0
			socket := newNativeSocket(t, func(req nativeRequest) (any, string) {
				switch req.Method {
				case "agent.get":
					if stage != "composer" && stage != "scrollback" {
						reads++
					}
					if stage == "read-failed" {
						return nil, "broken_read"
					}
					state := "idle"
					if stage == "stuck" || stage == "agent" && reads < 3 {
						state = "unknown"
					}
					return nativeAgent("agent_info", state), ""
				case "pane.read":
					if stage == "composer" || stage == "flash" {
						reads++
					}
					if stage == "composer" && reads < 3 {
						return nativePaneRead(req, "Starting the engine..."), ""
					}
					// A splash frame may paint the composer glyph once before
					// the TUI takes keys: one read of it is not a live composer.
					if stage == "flash" && (reads == 1 || reads == 3) {
						return nativePaneRead(req, "Starting the engine..."), ""
					}
					// An old composer row stays in the scrollback of a pane still starting.
					if stage == "scrollback" {
						reads++
						if reads <= 3 && req.Params["source"] == "visible" {
							return nativePaneRead(req, "Starting the engine..."), ""
						}
					}
					return nativePaneRead(req, "❯ "), ""
				case "agent.prompt":
					if reads < 3 || (stage == "flash" || stage == "scrollback") && reads < 6 {
						t.Errorf("input before native birth readiness: %d reads", reads)
					}
					return nativeAgent("agent_prompted", "working"), ""
				default:
					return nil, "unexpected_method"
				}
			})
			target := Target{
				Backend:    "herdr",
				SeatID:     "birth-seat",
				SocketPath: socket.path,
				Pane:       "w1:p2",
				Engine:     "cc",
			}
			engine := nativeEngine(t, target)
			engine.options.ComposerWait, engine.options.Poll = 20*time.Millisecond, time.Millisecond
			engine.options.Clock = newBirthPublishClock()
			result, err := engine.Call(context.Background(), Request{Target: "new-chat", Message: "birth brief"})
			switch stage {
			case "stuck":
				if err != nil || result.Code != CodeUndelivered || result.Typed ||
					!strings.Contains(result.Message, "startup") {
					t.Fatalf("stuck birth must refuse without typing: result=%+v err=%v", result, err)
				}
			case "read-failed":
				if err == nil || !strings.Contains(err.Error(), "broken_read") || result.Typed {
					t.Fatalf("read failure became absence/readiness: result=%+v err=%v", result, err)
				}
			default:
				if err != nil || result.Code != 0 || !result.Typed {
					t.Fatalf("delivery after native birth: result=%+v err=%v", result, err)
				}
			}
			prompts := 0
			for _, req := range socket.calls() {
				if req.Method == "agent.prompt" {
					prompts++
				}
			}
			want := 1
			if stage == "stuck" || stage == "read-failed" {
				want = 0
			}
			if prompts != want {
				t.Fatalf("submitted %d prompts, want %d", prompts, want)
			}
		})
	}
}

// The durable reservation can precede publication of the canonical pane.
func TestHerdrCallWaitsForPanePublication(t *testing.T) {
	for _, publish := range []bool{true, false} {
		t.Run(fmt.Sprint(publish), func(t *testing.T) {
			t.Setenv("TMUX_TMPDIR", t.TempDir())
			socket := newNativeSocket(t, func(req nativeRequest) (any, string) {
				if req.Method == "pane.read" {
					return nativePaneRead(req, "❯ "), ""
				}
				if req.Method == "agent.get" {
					return nativeAgent("agent_info", "idle"), ""
				}
				return nativeAgent("agent_prompted", "working"), ""
			})
			target := Target{
				Backend:    "herdr",
				SeatID:     "birth-seat",
				SocketPath: socket.path,
				Pane:       "w1:p2",
				Engine:     "cc",
			}
			engine := nativeEngine(t, target)
			values, err := paths.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			db := fleetdb.OpenSharedState(context.Background(), values)
			defer func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			}()
			seat, found, err := db.Seat(context.Background(), target.SeatID)
			if err != nil || !found {
				t.Fatalf("birth seat: found=%t err=%v", found, err)
			}
			published := seat
			seat.HerdrPane, seat.HerdrTerminalID = "", ""
			if err := db.PutSeat(context.Background(), seat); err != nil {
				t.Fatal(err)
			}
			target.Pane = ""
			engine.names = nativeNames{target: target}
			engine.options.ComposerWait, engine.options.Poll = 3*time.Millisecond, time.Millisecond
			clk := newBirthPublishClock()
			clk.publish = func() {
				if publish {
					if err := db.PutSeat(context.Background(), published); err != nil {
						t.Error(err)
					}
				}
			}
			engine.options.Clock = clk
			result, err := engine.Call(context.Background(), Request{Target: "birth-chat", Message: "birth brief"})
			if publish {
				if err != nil || result.Code != 0 || !result.Typed || result.Pane != "w1:p2" {
					t.Fatalf("pane publication: result=%+v err=%v", result, err)
				}
			} else if err != nil || result.Code != CodeUndelivered || result.Typed || !strings.Contains(result.Message, "publish") {
				t.Fatalf("unpublished pane must refuse: result=%+v err=%v", result, err)
			}
		})
	}
}

// newBirthPublishClock starts a stepping clock on a fixed epoch.
func newBirthPublishClock() *birthPublishClock {
	epoch := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return &birthPublishClock{Clock: clock.NewFake(epoch), now: epoch}
}

// birthPublishClock is a stepping clock: Now stands still until a Sleep, or
// a fixture's advance, moves it, so a wait counts the calls made, never the
// host's speed. Its mutex lets a fixture serving another goroutine advance it.
type birthPublishClock struct {
	clock.Clock
	mu      sync.Mutex
	now     time.Time
	publish func()
}

func (c *birthPublishClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *birthPublishClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *birthPublishClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.advance(d)
	if c.publish != nil {
		publish := c.publish
		c.publish = nil
		publish()
	}
	return nil
}

func TestHerdrStartupGoneFailsFast(t *testing.T) {
	for _, stage := range []string{"pane", "native"} {
		t.Run(stage, func(t *testing.T) {
			socket := newNativeSocket(t, func(_ nativeRequest) (any, string) {
				return nativeAgent("agent_info", "unknown"), ""
			})
			target := Target{
				Backend:    "herdr",
				SeatID:     "birth-seat",
				SocketPath: socket.path,
				Pane:       "w1:p2",
				Engine:     "cc",
			}
			engine := nativeEngine(t, target)
			values, err := paths.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			db := fleetdb.OpenSharedState(context.Background(), values)
			defer func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			}()
			clk := newBirthPublishClock()
			engine.options.Clock = clk
			engine.options.ComposerWait, engine.options.Poll = 20*time.Millisecond, time.Millisecond
			if stage == "pane" {
				seat, _, err := db.Seat(context.Background(), target.SeatID)
				if err != nil {
					t.Fatal(err)
				}
				seat.HerdrPane, seat.HerdrTerminalID = "", ""
				if err := db.PutSeat(context.Background(), seat); err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(filepath.Join(values.ProcRoot, "42")); err != nil {
					t.Fatal(err)
				}
				target.Pane = ""
			} else {
				clk.publish = func() {
					if err := db.DeleteSeat(context.Background(), target.SeatID); err != nil {
						t.Error(err)
					}
				}
			}
			engine.names = nativeNames{target: target}
			start := clk.Now()
			result, err := engine.Call(context.Background(), Request{Target: "birth-chat", Message: "brief"})
			if err != nil || result.Code != CodeUndelivered || result.Typed || result.Status != statusUndelivered {
				t.Fatalf("gone %s: result=%+v err=%v", stage, result, err)
			}
			if elapsed := clk.Now().Sub(start); elapsed > engine.options.Poll {
				t.Fatalf("gone %s waited %s instead of failing on proof", stage, elapsed)
			}
		})
	}
}

// TestHerdrCallHoldsAComposerRowOutsideTheBoxLonger: only a row in Claude's own
// input box is read again at once; any other could be a splash frame's.
func TestHerdrCallHoldsAComposerRowOutsideTheBoxLonger(t *testing.T) {
	for _, row := range []struct {
		name, screen string
		want         time.Duration
	}{
		{name: "in the box", screen: "────────\n❯ \n────────", want: 75 * time.Millisecond},
		{name: "outside it", screen: "Welcome\n❯ ", want: 750 * time.Millisecond},
	} {
		t.Run(row.name, func(t *testing.T) {
			socket := newNativeSocket(t, func(req nativeRequest) (any, string) {
				switch req.Method {
				case "agent.get":
					return nativeAgent("agent_info", "idle"), ""
				case "pane.read":
					return nativePaneRead(req, row.screen), ""
				default:
					return nativeAgent("agent_prompted", "working"), ""
				}
			})
			target := Target{Backend: "herdr", SocketPath: socket.path, Pane: "w1:p2", Engine: "cc"}
			engine := nativeEngine(t, target)
			clk := newBirthPublishClock()
			started := clk.Now()
			engine.options.Clock, engine.options.Poll = clk, 250*time.Millisecond
			if _, err := engine.CallTarget(context.Background(), target, Request{Message: "hello"}); err != nil {
				t.Fatal(err)
			}
			if waited := clk.Now().Sub(started).Truncate(time.Millisecond); waited != row.want {
				t.Fatalf("waited %v, want %v", waited, row.want)
			}
		})
	}
}
