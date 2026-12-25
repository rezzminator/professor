package reload

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

const (
	// thenShownReads bounds the wait for the follow-up to show in the composer.
	thenShownReads = 40
	thenPoll       = 200 * time.Millisecond
	thenFirstLook  = 25 * time.Millisecond
	// thenProofReads bounds the reads after one Enter that prove neither the
	// follow-up gone nor the follow-up still there.
	thenProofReads = 10
	thenClearPoll  = 50 * time.Millisecond
	thenClearMax   = 200
)

// enterPresses is how often Enter is pressed on a follow-up the composer still
// holds: at most presses times, before ahead of each, odd and even the waits
// after an odd and an even one, held the reads that must show it before the next.
type enterPresses struct {
	presses           int
	before, odd, even time.Duration
	held              int
}

var (
	typedPresses = enterPresses{presses: 24, odd: 150 * time.Millisecond, even: 400 * time.Millisecond, held: 1}
	// A pasted follow-up gets spawn's promptSubmitTries, and the wait before
	// each Enter that keeps it from reaching the TUI ahead of the paste.
	pastedPresses = enterPresses{
		presses: thenSubmitPresses, before: 150 * time.Millisecond, odd: thenPoll, even: thenPoll, held: thenProofReads,
	}
)

// thenSubmitPresses is how many times Enter is pressed on a pasted follow-up.
const thenSubmitPresses = 4

// thenDraft is the --then follow-up while this worker answers for it: from the
// moment it is put into a composer proven empty until it is a turn or back out.
type thenDraft struct {
	text   string
	engine pfmengine.ID
	pane   seatScreen
	clock  clock.Clock
	stderr io.Writer
}

// read is one read of the composer: its frame and what it proves.
func (draft thenDraft) read(ctx context.Context) (string, composerHold, error) {
	capture, err := draft.pane.capture(ctx)
	if err != nil {
		return "", holdUnread, err
	}
	hold, err := draft.hold(capture, draft.pane.styled(ctx))
	return capture, hold, err
}

// awaitShown waits until the composer shows the whole follow-up and nothing
// else, and returns what the last read proved. A failed read is reported and
// waited out like any other that proves nothing.
func (draft thenDraft) awaitShown(ctx context.Context) (composerHold, error) {
	pace := clock.Pace{Clock: draft.clock, Every: thenPoll}
	pace.Hurry(thenFirstLook)
	hold := holdUnread
	for read := 0; read < thenShownReads; {
		_, seen, err := draft.read(ctx)
		if err != nil {
			fmt.Fprintf(draft.stderr, "pfm chat reload --then: confirm typed text (try %d): %v\n", read+1, err)
		} else if hold = seen; hold == holdOurs {
			return hold, nil
		}
		full, err := pace.Next(ctx)
		if err != nil {
			return hold, fmt.Errorf("reload --then: confirm typed text: %w", err)
		}
		if full {
			read++
		}
	}
	return hold, nil
}

// submit presses Enter until a read proves the follow-up left the composer:
// its turn shows, or a drawn composer without it. Another Enter goes out only
// on reads that show it still there, alone: one on an emptied composer would
// submit whatever its owner has begun to type.
func (draft thenDraft) submit(ctx context.Context, baseline string, how enterPresses) (bool, composerHold, error) {
	hold := holdOurs
	for press := 1; press <= how.presses; press++ {
		if how.before > 0 {
			standing, seen, taken, err := draft.standing(ctx, baseline, how.before)
			if err != nil || !standing {
				// Gone before any Enter is not a submission: it was never ours to claim.
				return press > 1 && (seen == holdNone || taken), seen, err
			}
		}
		if err := draft.pane.key(ctx, "Enter"); err != nil {
			return false, hold, fmt.Errorf("reload --then: submit prompt (press %d): %w", press, err)
		}
		wait := how.odd
		if press%2 == 0 {
			wait = how.even
		}
		held := 0
		for read := 1; held < how.held; read++ {
			if read > thenProofReads {
				return false, hold, nil
			}
			if err := draft.clock.Sleep(ctx, wait); err != nil {
				return false, hold, fmt.Errorf("reload --then: verify prompt submit: %w", err)
			}
			wait = thenPoll
			capture, seen, err := draft.read(ctx)
			if err != nil {
				fmt.Fprintf(draft.stderr, "pfm chat reload --then: verify prompt submit (read %d): %v\n", read, err)
				hold = holdUnread
				continue
			}
			hold = seen
			if hold == holdNone || draft.taken(baseline, capture) {
				return true, hold, nil
			}
			if hold == holdMixed {
				return false, hold, nil
			}
			if hold == holdOurs {
				held++
			}
		}
	}
	return false, hold, nil
}

// standing waits wait out and reads the composer again: true while it still
// shows the follow-up whole and alone. A read that proves nothing is read again.
func (draft thenDraft) standing(
	ctx context.Context, baseline string, wait time.Duration,
) (standing bool, hold composerHold, taken bool, err error) {
	for read := 1; ; read++ {
		if err := draft.clock.Sleep(ctx, wait); err != nil {
			return false, hold, false, fmt.Errorf("reload --then: submit prompt: %w", err)
		}
		wait = thenPoll
		capture, seen, readErr := draft.read(ctx)
		if readErr != nil {
			fmt.Fprintf(draft.stderr, "pfm chat reload --then: read before submit (read %d): %v\n", read, readErr)
		} else if hold = seen; hold != holdUnread {
			return hold == holdOurs, hold, draft.taken(baseline, capture), nil
		}
		if read >= thenProofReads {
			return false, hold, false, nil
		}
	}
}

// clear takes the follow-up back out, a line per round, each round only on a
// read that shows it alone. False: it is still there, or cannot be read.
func (draft thenDraft) clear(ctx context.Context) (bool, error) {
	for range thenClearMax {
		_, hold, err := draft.read(ctx)
		if err != nil {
			return false, err
		}
		switch hold {
		case holdNone:
			return true, nil
		case holdOurs, holdPart:
		default:
			return false, nil
		}
		// Ctrl+U empties the line; Backspace then joins it to the one above, or
		// takes out a collapsed paste.
		for _, key := range []string{"C-u", "BSpace"} {
			if err := draft.pane.key(ctx, key); err != nil {
				return false, err
			}
		}
		if err := draft.clock.Sleep(ctx, thenClearPoll); err != nil {
			return false, err
		}
	}
	return false, nil
}
