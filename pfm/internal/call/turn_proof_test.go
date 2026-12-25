package call

import (
	"cmp"
	"context"
	"reflect"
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
