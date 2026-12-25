package reload

import (
	"context"
	"errors"
	"fmt"
	"io"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/clock"
)

// thenTurnReads bounds the wait for the turn of a follow-up Herdr accepted but
// showed no turn for.
const thenTurnReads = 25

// then sends the --then turn to the reborn native chat once its composer is
// ready. stored says the message's stored copy waits for the chat's first
// prompt; the returned one says so afterwards. One copy is left after a
// failure: the stored one, a saved file, or the text in the composer.
func (n *nativeReload) then(ctx context.Context, seatID string, stored bool, stderr io.Writer) (bool, error) {
	fate, err := n.sendThen(ctx, stored, stderr)
	switch {
	case err == nil || fate == fateLeft:
		if !stored {
			return false, err
		}
		if dropErr := dropThen(n.options.SIDDir, seatID); dropErr != nil {
			fmt.Fprintf(stderr, "pfm chat reload: --then was typed, but its stored copy stays: %v\n", dropErr)
		}
		return false, err
	case stored:
		return true, err
	}
	path := ThenBackstopPath(n.options.SIDDir, seatID) + "-failed"
	if saveErr := saveUnsentThen(path, n.request.Then); saveErr != nil {
		return false, errors.Join(err, fmt.Errorf("save the --then message %q: %w", n.request.Then, saveErr))
	}
	return false, fmt.Errorf("%w; the message is saved in %s", err, path)
}

// sendThen types the turn through call's door and, when the door proved no
// turn, judges the composer itself: a follow-up still in it was not delivered.
func (n *nativeReload) sendThen(ctx context.Context, stored bool, stderr io.Writer) (thenFate, error) {
	if err := n.ready(ctx, false, true); err != nil {
		return fateUnseen, fmt.Errorf("native reload --then: %w", err)
	}
	if err := n.refreshTarget(ctx); err != nil {
		return fateUnseen, err
	}
	result, err := n.door.CallTarget(ctx, n.target, pfmcall.Request{Message: n.request.Then})
	if err != nil {
		return fateUnseen, fmt.Errorf("native reload --then: %w", err)
	}
	if result.Code == 0 && result.Status != pfmcall.StatusDeliveredUnproven {
		return fateUnseen, nil
	}
	unconfirmed := fmt.Errorf("native reload --then unconfirmed: %s", result.Message)
	if !result.Typed {
		return fateUnseen, unconfirmed
	}
	draft := thenDraft{
		text: n.request.Then, engine: n.request.Engine, pane: n.pane(), clock: n.options.Clock, stderr: stderr,
	}
	hold, taken, err := draft.awaitTurn(ctx, n.idle)
	if taken || err != nil {
		return fateUnseen, err
	}
	fate := fateLeft
	if stored || hold != holdOurs {
		fate = draft.takeBack(ctx, hold)
	}
	if fate == fateLeft {
		return fate, fmt.Errorf("%w; it is still in the composer, unsent: press Enter there to send it", unconfirmed)
	}
	return fate, fmt.Errorf("%w; %s", unconfirmed, fate)
}

// awaitTurn waits for a follow-up Herdr accepted to show as a turn, pressing
// nothing, and returns what the last read of the composer proved.
func (draft thenDraft) awaitTurn(ctx context.Context, baseline string) (composerHold, bool, error) {
	pace := clock.Pace{Clock: draft.clock, Every: thenPoll}
	pace.Hurry(thenFirstLook)
	hold := holdUnread
	for read := 0; read < thenTurnReads; {
		capture, seen, err := draft.read(ctx)
		if err != nil {
			fmt.Fprintf(draft.stderr, "pfm chat reload --then: look for the turn (read %d): %v\n", read+1, err)
		} else if hold = seen; draft.taken(baseline, capture) {
			return hold, true, nil
		}
		full, err := pace.Next(ctx)
		if err != nil {
			return hold, false, fmt.Errorf("native reload --then: wait for its turn: %w", err)
		}
		if full {
			read++
		}
	}
	return hold, false, nil
}
