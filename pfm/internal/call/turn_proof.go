package call

import (
	"context"
	"strings"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// deliveryProven distinguishes a cleared composer from evidence that the turn
// moved into the transcript/engine. A busy delivery needs queue-specific
// evidence; the spinner was already present before we typed and proves only
// the older turn.
func deliveryProven(engine pfmengine.ID, before, after, message string, queued, fileBacked bool) bool {
	pastComposer := withoutLastComposerLine(after)
	if messageVisible(pastComposer, message) ||
		(fileBacked && HasPastePlaceholder(pastComposer)) {
		return true
	}
	if queued {
		return queueProofPattern.MatchString(after) &&
			!queueProofPattern.MatchString(before)
	}
	return !IsBusyFor(engine, before) && IsBusyFor(engine, after)
}

// TurnTaken reports that after shows message submitted as a turn: a drawn
// composer holding none of it, and, new since before, the message past the
// composer, the engine at work, or, for a queued one, its queue mark. It is
// what the settles after an Enter wait for, so a frame that proves it needs no
// further pause; false proves nothing and the full settle still decides.
func TurnTaken(engine pfmengine.ID, before, after, message string, queued, fileBacked bool) bool {
	if !ComposerRowShown(after) {
		return false
	}
	held, sent := normalizeSpace(composerEcho(after, true)), normalizeSpace(message)
	if HasPastePlaceholder(held) || strings.Contains(held, headRunes(sent, 24)) ||
		strings.Contains(held, tailRunes(sent, 40)) {
		return false
	}
	past := withoutLastComposerLine(before)
	if messageVisible(past, message) {
		message = "" // an earlier send of the same text is no trace of this one
	}
	return deliveryProven(engine, before, after, message, queued, fileBacked && !HasPastePlaceholder(past))
}

func proofExpectation(queued bool) string {
	if queued {
		return "queue indicator"
	}
	return "engine processing state"
}

func withoutLastComposerLine(capture string) string {
	composer := composerLastLine(capture)
	if composer == "" {
		return capture
	}
	lines := strings.Split(capture, "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		if lines[index] == composer {
			lines = append(lines[:index], lines[index+1:]...)
			break
		}
	}
	return strings.Join(lines, "\n")
}

func messageVisible(capture, message string) bool {
	capture = normalizeSpace(capture)
	message = normalizeSpace(message)
	if capture == "" || message == "" {
		return false
	}
	if len([]rune(message)) <= 80 {
		return strings.Contains(capture, message)
	}
	return strings.Contains(capture, headRunes(message, 40)) ||
		strings.Contains(capture, tailRunes(message, 40))
}

// settleTurn waits settle for a submitted message to show as a turn and
// returns the pane as read last saw it. A read a quarter and a half of the way in ends
// the wait only when taken holds on it; anything else, a failed read included,
// waits the whole settle out and is judged on the read at its end.
func (engine *Engine) settleTurn(
	ctx context.Context, settle time.Duration, read func(context.Context) (string, error), taken func(string) bool,
) (capture string, proven bool, err error) {
	quarter := settle / 4
	for _, pause := range []time.Duration{quarter, quarter, settle - 2*quarter} {
		engine.sleepContext(ctx, pause)
		if capture, err = read(ctx); err == nil && taken(capture) {
			return capture, true, nil
		}
	}
	return capture, false, err
}
