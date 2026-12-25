package call

import (
	"cmp"
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// TestTurnTakenNeedsNewEvidenceAndAnEmptiedComposer: every doubt answers false,
// which costs the caller its full settle, never a message.
func TestTurnTakenNeedsNewEvidenceAndAnEmptiedComposer(t *testing.T) {
	const message = "run the port"
	const idle = "conversation\n❯ "
	long := strings.Repeat("carry the body whole ", 20)
	for _, row := range []struct {
		name               string
		before, after      string
		message            string
		queued, fileBacked bool
		want               bool
	}{
		{name: "message past an empty composer", before: idle, after: "❯ run the port\nreply\n❯ ", want: true},
		{name: "engine newly at work", before: idle, after: "✻ Thinking… (3s · esc to interrupt)\n❯ ", want: true},
		{name: "queue mark", before: "✻ Thinking… (3s · esc to interrupt)\n❯ ", queued: true, after: "Press up to edit queued messages\n❯ ", want: true},
		{name: "queued, no mark", before: "✻ Thinking… (3s · esc to interrupt)\n❯ ", queued: true, after: "✻ Thinking… (4s · esc to interrupt)\n❯ "},
		{name: "paste placeholder past the composer", before: idle, after: "❯ [Pasted text #1 +20 lines]\n❯ ", message: long, fileBacked: true, want: true},
		{name: "composer holds it", before: idle, after: "run the port\n❯ run the port"},
		{name: "composer holds a placeholder", before: idle, after: "✻ Thinking… (3s · esc to interrupt)\n❯ [Pasted text #1 +20 lines]"},
		{name: "composer holds its tail alone", before: idle, message: long, after: long + "\n❯ whole carry the body whole carry the body whole"},
		{name: "composer empty, no trace", before: idle, after: idle},
		{name: "same text sent earlier", before: "❯ run the port\nreply\n❯ ", after: "❯ run the port\nreply\n❯ "},
		{name: "same text sent earlier, now at work", before: "❯ run the port\nreply\n❯ ", after: "❯ run the port\n✻ Thinking… (3s · esc to interrupt)\n❯ ", want: true},
		{name: "no composer drawn", before: idle, after: "run the port\n"},
		{name: "blank frame", before: idle},
	} {
		t.Run(row.name, func(t *testing.T) {
			got := TurnTaken(
				pfmengine.Claude,
				row.before,
				row.after,
				cmp.Or(row.message, message),
				row.queued,
				row.fileBacked,
			)
			if got != row.want {
				t.Fatalf("TurnTaken(%q -> %q) = %v, want %v", row.before, row.after, got, row.want)
			}
		})
	}
}

// TestTheSettleAfterAnEnterEndsOnlyOnProofOfTheTurn: a frame that shows the
// turn ends the call at once, one that proves nothing waits both settles out,
// and a swallowed Enter is pressed again no sooner than the whole settle.
func TestTheSettleAfterAnEnterEndsOnlyOnProofOfTheTurn(t *testing.T) {
	const ms = time.Millisecond
	for _, row := range []struct {
		name          string
		enterAfter    int
		submitCapture string
		status        string
		enters        []time.Duration
		// after is how long the call ran on past its last Enter.
		after time.Duration
	}{
		{name: "the turn shows", status: "delivered", enters: []time.Duration{0}, after: 100 * ms},
		{
			name: "only an empty composer shows", submitCapture: "elsewhere\n❯ ", status: "delivered_unproven",
			enters: []time.Duration{0}, after: 900 * ms,
		},
		{name: "the first Enter is swallowed", enterAfter: 2, status: "delivered", enters: []time.Duration{0, 400 * ms}, after: 100 * ms},
		{name: "no Enter is taken", enterAfter: 9, status: "typed_unconfirmed", enters: []time.Duration{0, 400 * ms}, after: 400 * ms},
	} {
		t.Run(row.name, func(t *testing.T) {
			fake := &fakeTmux{
				capture: "conversation\n❯ ", submitOnEnter: true,
				submitOnEnterAfter: row.enterAfter, submitCapture: row.submitCapture,
			}
			engine := newTestEngine(t, "cc-settle", fake)
			engine.options.EnterSettle, engine.options.ProofSettle = 400*ms, 500*ms
			fake.clock = engine.options.Clock
			result, err := engine.Call(context.Background(), Request{Target: "chat", Message: "run the port"})
			if err != nil || result.Status != row.status {
				t.Fatalf("Call = %+v, %v; want %s", result, err, row.status)
			}
			var enters []time.Duration
			for _, at := range fake.enterAt {
				enters = append(enters, at.Sub(fake.enterAt[0]))
			}
			if !reflect.DeepEqual(enters, row.enters) {
				t.Fatalf("Enter at %v, want %v", enters, row.enters)
			}
			if got := fake.clock.Now().Sub(fake.enterAt[len(enters)-1]).Round(ms); got != row.after {
				t.Fatalf("the call ran on %v past its last Enter, want %v", got, row.after)
			}
		})
	}
}

func TestBlindDeliveryProofStatesMissingComposerLine(t *testing.T) {
	fake := &fakeTmux{
		capture:       "conversation\n❯ ",
		submitOnEnter: true,
		submitCapture: "response started\n❯ ",
		proofCapture:  "terminal redraw without a visible prompt",
	}
	engine := newTestEngine(t, "cc-proof-blind", fake)
	result, err := engine.Call(context.Background(), Request{
		Target:  "chat",
		Message: "blind proof body",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Code != 0 || result.Status != "delivered_unproven" ||
		result.Message != "delivered-unproven into \"%1\" — input cleared, but the pane capture below shows neither the message past the input bar nor the expected engine processing state (proof caveat: no composer line was visible in capture or scrollback; submission was confirmed, but the screen proof is blind)" {
		t.Fatalf("blind proof receipt = %+v", result)
	}
}

// TestHerdrRawSettleEndsOnTheTurn: the wait after the raw path's Enter ends at
// the first look that shows the turn; without that proof the whole settle is
// waited out before the screen is judged.
func TestHerdrRawSettleEndsOnTheTurn(t *testing.T) {
	tool, _ := openCodeScreen(t, "tool_running")
	queued, _ := openCodeScreen(t, "tool_queued")
	const midTool = "typed while tool runs"
	for _, row := range []struct {
		name, message, before string
		engine                pfmengine.ID
		// after is what the reads past the Enter show, the last one from then on.
		after  []string
		status string
		want   time.Duration
	}{
		{
			name: "the message stands above an empty composer", message: "hello", engine: pfmengine.Codex, before: "› ",
			after: []string{"hello\n› "}, status: statusDelivered, want: 100 * time.Millisecond,
		},
		{
			name: "only an empty composer shows", message: "hello", engine: pfmengine.Codex, before: "› ",
			after: []string{"other\n› "}, status: statusDelivered, want: 400 * time.Millisecond,
		},
		{
			name: "a busy OpenCode draws its queue mark a look late", message: midTool, engine: pfmengine.OpenCode, before: tool,
			after: []string{"  " + midTool + "\n" + tool, queued}, status: statusQueued, want: 200 * time.Millisecond,
		},
		{
			name: "an OpenCode box still draws the message a look after the transcript", message: "hello",
			engine: pfmengine.OpenCode, before: openCodeTestScreen(""),
			after:  []string{"  hello\n" + openCodeTestScreen("hello"), "  hello\n" + openCodeTestScreen("")},
			status: statusDelivered, want: 200 * time.Millisecond,
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			entered, reads := false, 0
			socket := newNativeSocket(t, func(request nativeRequest) (any, string) {
				switch request.Method {
				case "pane.read":
					if entered {
						reads++
						return nativePaneRead(request, row.after[min(reads, len(row.after))-1]), ""
					}
					return nativePaneRead(request, row.before), ""
				case "pane.send_keys":
					entered = true
				}
				return map[string]any{"type": "ok"}, ""
			})
			target := Target{Backend: "herdr", SocketPath: socket.path, Pane: "w1:p2", Engine: string(row.engine)}
			engine := nativeEngine(t, target)
			clk := newBirthPublishClock()
			started := clk.Now()
			engine.options.Clock, engine.options.EnterSettle = clk, 400*time.Millisecond
			engine.options.DisableSignature = true
			result, err := engine.CallTarget(context.Background(), target, Request{Message: row.message})
			if err != nil || result.Status != row.status || result.SubmitRetries != 1 {
				t.Fatalf("raw call = %+v (%v), want %s with one Enter", result, err, row.status)
			}
			if waited := clk.Now().Sub(started).Truncate(time.Millisecond); waited != row.want {
				t.Fatalf("waited %v, want %v", waited, row.want)
			}
		})
	}
}

// TestFailedReadsAfterAnEnterBringNoSecondOne: an Enter on a composer nobody
// read could submit a person's draft, so the next round reads first.
func TestFailedReadsAfterAnEnterBringNoSecondOne(t *testing.T) {
	fake := &fakeTmux{capture: "conversation\n❯ ", submitOnEnter: true}
	engine := newTestEngine(t, "cc-enter-unread", fake)
	engine.tmux = &unreadAfterEnter{Tmux: engine.tmux, fake: fake, left: 3}
	result, err := engine.Call(context.Background(), Request{Target: "chat", Message: "read me before pressing again"})
	if err != nil {
		t.Fatal(err)
	}
	enters := 0
	for _, key := range fake.keys {
		if key == "Enter" {
			enters++
		}
	}
	if result.Code != 0 || result.Status == "typed_unconfirmed" || enters != 1 {
		t.Fatalf("result = %+v keys %q, want a confirmed delivery on one Enter", result, fake.keys)
	}
}

// unreadAfterEnter fails the first left reads once an Enter went out.
type unreadAfterEnter struct {
	Tmux
	fake *fakeTmux
	left int
}

func (tmux *unreadAfterEnter) Capture(
	ctx context.Context, socketPath, target string, styled bool, history int,
) (string, error) {
	tmux.fake.mu.Lock()
	entered := slices.Contains(tmux.fake.keys, "Enter")
	tmux.fake.mu.Unlock()
	if entered && tmux.left > 0 {
		tmux.left--
		return "", errors.New("capture-pane: transient")
	}
	return tmux.Tmux.Capture(ctx, socketPath, target, styled, history)
}
