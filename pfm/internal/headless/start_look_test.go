package headless

import (
	"context"
	"errors"
	"testing"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// A look that finds no hold never shortens a wait, and what a timed-out one
// could not see is said, never taken for a quiet chat.
func TestATimedOutAwaitSaysWhatItLastSaw(t *testing.T) {
	unread := errors.New("no such pane")
	for _, tc := range []struct {
		name  string
		found bool
		look  func(context.Context, Chat) (StartLook, error)
		want  string
	}{
		{"nobody looks", true, nil, "the chat did not answer in time"},
		{
			"the screen cannot be read", true,
			func(context.Context, Chat) (StartLook, error) { return StartLook{}, unread },
			"the chat did not answer in time: its transcript never showed the prompt; its screen could not be read: no such pane",
		},
		{
			"a look that finds no hold", true,
			func(context.Context, Chat) (StartLook, error) {
				return StartLook{State: "idle", Screen: "a prompt"}, nil
			},
			"the chat did not answer in time: its transcript never showed the prompt; " +
				"it was last idle; its screen showed: a prompt",
		},
		{
			"the chat was never found", false,
			func(context.Context, Chat) (StartLook, error) { return StartLook{}, unread },
			"the chat did not answer in time: pfm never found the chat among the live ones",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := fastOptions()
			options.Look, options.Grace = tc.look, 2*options.Timeout
			run := startAwait(func(context.Context) (Chat, bool, error) {
				if !tc.found {
					return Chat{}, false, nil
				}
				return Chat{Name: "fresh", Engine: pfmengine.Codex, Live: true}, true, nil
			}, options)
			turn, err := run.result(t)
			if !errors.Is(err, ErrAwaitTimeout) || err.Error() != tc.want ||
				turn.WaitedSeconds < options.Timeout.Seconds() {
				t.Fatalf(
					"Await() = %v after %.1fs, want %q after the whole %s",
					err,
					turn.WaitedSeconds,
					tc.want,
					options.Timeout,
				)
			}
		})
	}
}

func TestTimeoutLineClaimsADeliveryOnlyWhenOneWasSeen(t *testing.T) {
	seen := awaitTimeoutError{"it was last idle"}
	for _, tc := range []struct {
		delivered bool
		err       error
		want      string
	}{
		{false, ErrAwaitTimeout, "w is still working after 9s — the message was delivered, the answer is not in yet"},
		{true, seen, "w is still working after 9s — the message was delivered, the answer is not in yet; it was last idle"},
		{false, seen, "w did not answer in 9s: it was last idle"},
	} {
		if got := TimeoutLine("w", Turn{Delivered: tc.delivered}, tc.err, 9*time.Second); got != tc.want {
			t.Errorf("TimeoutLine(delivered %t, %v) = %q, want %q", tc.delivered, tc.err, got, tc.want)
		}
	}
}

// A hold the last look alone shows still ends a timed-out wait as a held start.
func TestATimedOutAwaitReportsAHeldStart(t *testing.T) {
	options := fastOptions()
	look := func(context.Context, Chat) (StartLook, error) { return StartLook{Hold: "a dialog"}, nil }
	options.Look = look
	err := timedOut(context.Background(), options, Chat{Engine: pfmengine.Codex}, false)
	if !errors.Is(err, ErrStartHeld) || err.Error() != "the chat cannot start: a dialog" {
		t.Fatalf("timedOut() = %v, want the held start", err)
	}
}
