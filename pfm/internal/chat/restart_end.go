package chat

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// RestartNote is the loss note of a Herdr chat `pfm restart` ended: it stays listed, to be opened again.
const RestartNote = "retired by pfm restart; resume recipe retained"

// stateLost is the liveness word of a Herdr seat whose pane is gone.
const stateLost = "lost"

// restartRetireLimit bounds the wait for an ended chat's supervisor to exit.
const restartRetireLimit = 5 * time.Second

// EndForRestart ends a Herdr chat through end and keeps its launch recipe and account, so it is listed and opens
// again. The end intent is stored first: while it stands the chat's supervisor leaves the seat alone and
// nothing opens it, so no opener overlaps the one that is going away.
func EndForRestart(
	ctx context.Context, chat headless.Chat, values paths.Values, end func(context.Context) error,
) (returnErr error) {
	if chat.Backend != spawn.BackendHerdr || chat.SeatID == "" {
		return end(ctx)
	}
	state := fleetdb.OpenSharedState(ctx, values)
	defer func() { returnErr = errors.Join(returnErr, state.Close()) }()
	seat, found, err := state.Seat(ctx, chat.SeatID)
	switch {
	case err != nil:
		return fmt.Errorf("read restart seat %s: %w", chat.SeatID, err)
	case !found || seat.Backend != spawn.BackendHerdr || seat.SessionID != chat.ID:
		return fmt.Errorf("restart target %s no longer matches its durable seat", chat.SeatID)
	}
	if _, err := state.ReadSeatRun(seat.SeatID); err != nil {
		return fmt.Errorf("preserve restart recipe before closing %s: %w", seat.SeatID, err)
	}
	if seat, err = setEndPending(ctx, state, values, seat, true); err != nil {
		return fmt.Errorf("record end intent of %s: %w", seat.SeatID, err)
	}
	if err := end(ctx); err != nil {
		// The chat still runs, so its seat is a live one again.
		_, undo := setEndPending(ctx, state, values, seat, false)
		return errors.Join(err, undo)
	}
	deadline := clock.Real.Now().Add(clock.Bound(restartRetireLimit))
	for {
		gone, err := gather.HerdrSeatRetired(ctx, gather.NewProcFS(values.ProcRoot), seat)
		if err != nil {
			return fmt.Errorf("verify restart seat %s retired: %w", seat.SeatID, err)
		}
		if gone {
			break
		}
		if !clock.Real.Now().Before(deadline) {
			return fmt.Errorf("restart seat %s supervisor still running after its chat ended; end intent retained",
				seat.SeatID)
		}
		if err := clock.Real.Sleep(ctx, 50*time.Millisecond); err != nil {
			return fmt.Errorf("wait for restart seat %s retirement: %w", seat.SeatID, err)
		}
	}
	// Before the seat row changes, so a failure here leaves the seat retryable.
	if err := herdr.RemoveReloadRecord(values.SIDDir, seat.SeatID); err != nil {
		return fmt.Errorf("remove ended seat reload record: %w", err)
	}
	before := seat
	seat.State, seat.EndPending, seat.LostNote = stateLost, false, RestartNote
	if err := state.UpdateSeat(ctx, before, seat); err != nil {
		return fmt.Errorf("retain restart seat %s for resume: %w", seat.SeatID, err)
	}
	return nil
}

// setEndPending stores whether seat has an end in flight, under the conversation's lock, and returns the row
// as stored.
func setEndPending(
	ctx context.Context, state *fleetdb.Store, values paths.Values, seat fleetdb.Seat, pending bool,
) (_ fleetdb.Seat, returnErr error) {
	unlock, err := fleetdb.LockSeat(ctx, values, fleetdb.ConversationIdentity(seat.SessionID, seat.SeatID))
	if err != nil {
		return seat, fmt.Errorf("lock seat %s: %w", seat.SeatID, err)
	}
	defer func() { returnErr = errors.Join(returnErr, unlock()) }()
	after := seat
	after.EndPending = pending
	if pending {
		after = endRecorded(after)
	}
	if err := state.UpdateSeat(ctx, seat, after); err != nil {
		return seat, fmt.Errorf("update seat %s: %w", seat.SeatID, err)
	}
	return after, nil
}
