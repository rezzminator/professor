package headless

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rezzminator/professor/pfm/internal/obs"
)

// ErrStartHeld ends a wait on a live chat whose engine opened on a dialog only
// its human clears (sign-in, trust, hooks review), so the prompt never reached
// the model. Its text names the dialog and the cure.
var ErrStartHeld = errors.New("the chat cannot start")

// StartLook is what one look at a starting chat found: its state, its screen's
// last lines, and the dialog holding it with the cure, empty for none.
type StartLook struct{ State, Screen, Hold string }

// awaitTimeoutError is ErrAwaitTimeout carrying what the chat last showed.
type awaitTimeoutError struct{ seen string }

func (err awaitTimeoutError) Error() string { return ErrAwaitTimeout.Error() + ": " + err.seen }
func (err awaitTimeoutError) Unwrap() error { return ErrAwaitTimeout }

// TimeoutLine words a wait that ran out, with what the chat last showed where
// the wait looked: err is Await's.
func TimeoutLine(name string, turn Turn, err error, waited time.Duration) string {
	seconds := int(waited.Seconds())
	var looked awaitTimeoutError
	if errors.As(err, &looked) && !turn.Delivered {
		return fmt.Sprintf("%s did not answer in %ds: %s", name, seconds, looked.seen)
	}
	line := fmt.Sprintf(
		"%s is still working after %ds — the message was delivered, the answer is not in yet", name, seconds,
	)
	if looked.seen != "" {
		line += "; " + looked.seen
	}
	return line
}

// startWatch looks at a chat that has not taken its prompt yet, once per chat
// lookup. A hold counts when two looks in a row show it: an engine still
// booting may draw a dialog it clears itself.
type startWatch struct {
	lookedAt time.Time
	hold     string
	unread   string // the last failed look's error, warned once
}

func (watch *startWatch) held(ctx context.Context, options AwaitOptions, chat Chat, resolvedAt time.Time) error {
	if options.Look == nil || watch.lookedAt.Equal(resolvedAt) {
		return nil
	}
	watch.lookedAt = resolvedAt
	look, err := options.Look(ctx, chat)
	if err != nil {
		// A failed look is no news: the wait goes on, and its timeout says what could not be read.
		if said := err.Error(); said != watch.unread {
			watch.unread = said
			obs.Logger(ctx).Warn("await: starting chat's screen could not be read", obs.FieldErr, said)
		}
		watch.hold = ""
		return nil
	}
	watch.unread = ""
	if look.Hold != "" && look.Hold == watch.hold {
		return fmt.Errorf("%w: %s", ErrStartHeld, look.Hold)
	}
	watch.hold = look.Hold
	return nil
}

// timedOut ends a wait that ran out, after one last look at the chat: ErrAwaitTimeout,
// or ErrStartHeld when that look finds the undelivered prompt's start held.
func timedOut(ctx context.Context, options AwaitOptions, chat Chat, delivered bool) error {
	if options.Look == nil {
		return ErrAwaitTimeout
	}
	if chat.Engine == "" {
		return awaitTimeoutError{"pfm never found the chat among the live ones"}
	}
	seen := ""
	if !delivered {
		seen = "its transcript never showed the prompt; "
	}
	look, err := options.Look(ctx, chat)
	switch {
	case err != nil:
		return awaitTimeoutError{fmt.Sprintf("%sits screen could not be read: %v", seen, err)}
	case !delivered && look.Hold != "":
		return fmt.Errorf("%w: %s", ErrStartHeld, look.Hold)
	}
	return awaitTimeoutError{fmt.Sprintf("%sit was last %s; its screen showed: %s", seen, look.State, look.Screen)}
}
