package gather

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// herdrStartGrace is how long a pane may run no seat-host of its seat before that is a fault: a seat just
// reserved whose host has not started yet, or a pane its restarted Herdr server restored.
const herdrStartGrace = 2 * time.Minute

// herdrEndGrace is how long a recorded end may still finish once the seat's supervisor is dead: its worker,
// or pfm restart, is on its last steps. Past it the one that recorded the end died with it.
const herdrEndGrace = 2 * time.Minute

// herdrEndLanding reports whether seat's end is in flight: recorded within herdrEndGrace of now, on either
// side, so a clock stepped back never holds an end for as long as the step.
func herdrEndLanding(seat fleetdb.Seat) bool {
	return seat.EndPending && clock.Real.Now().Sub(time.Unix(seat.UpdatedAt, 0)).Abs() < herdrEndGrace
}

// herdrSeatLive is the one durable state a scan may retire.
const herdrSeatLive = "live"

// herdrSeatLost is the state of a seat whose chat died with no end: its resume recipe is kept.
const herdrSeatLost = "lost"

// retireDeadHerdrSeat writes the lost state pfm's restart retire writes, through
// UpdateSeat's compare-and-set on the row the proof read: a concurrent bind,
// restore or end changes that row and refuses this write. Only a live row
// retires; a seat with an end in flight (herdrEndLanding) belongs to that
// lifecycle, and an end nobody finished is cleared, or nothing would ever
// retire or reopen the seat.
// reason says how the death was proved (herdrHostExited, herdrSocketGone).
func retireDeadHerdrSeat(
	ctx context.Context,
	db *fleetdb.Store,
	seat fleetdb.Seat,
	reason string,
) (fleetdb.Seat, error) {
	if seat.State != herdrSeatLive || herdrEndLanding(seat) {
		return seat, nil
	}
	before := seat
	if seat.EndPending {
		reason += " before its end finished"
	}
	seat.State, seat.EndPending = herdrSeatLost, false
	seat.LostNote = "retired by pfm scan: " + reason + "; resume recipe retained"
	if err := db.UpdateSeat(ctx, before, seat); err != nil {
		return before, fmt.Errorf("retire dead seat %s: %w", seat.SeatID, err)
	}
	return seat, nil
}

// herdrReservationErr judges a seat with no saved supervisor that Herdr lists no pane for: one that never named a
// pane is a failed birth (errHerdrBirthFailed), left by a pfm that reserved a tab's seat before Herdr made the tab;
// nil for a seat that once named a pane, which its pane's absence judges.
func herdrReservationErr(seat fleetdb.Seat) error {
	if seat.HerdrPane != "" {
		return nil
	}
	return fmt.Errorf("seat %s %w", seat.SeatID, errHerdrBirthFailed)
}

// retireFailedHerdrBirth retires a reservation that names no pane as the failed birth it is, the state a seat-host writes for its own failed birth, through UpdateSeat's compare-and-set on the
// row the proof read, and logs one WARN naming the seat. A read-only listing, or a seat whose end is
// in flight, leaves the row as it is; a refused write is the listing's error.
func retireFailedHerdrBirth(ctx context.Context, db *fleetdb.Store, seat fleetdb.Seat, readOnly bool) error {
	if readOnly || seat.State != herdrSeatLive || herdrEndLanding(seat) {
		return nil
	}
	before := seat
	seat.State, seat.EndPending = "failed", false
	seat.LostNote = "retired by pfm scan: birth failed: it names no pane"
	if err := db.UpdateSeat(ctx, before, seat); err != nil {
		return fmt.Errorf("HERDR ERROR %s: retire failed birth of seat %s: %w", seat.HerdrSocket, seat.SeatID, err)
	}
	obs.Logger(ctx).Warn("gather.herdr.birth_failed", obs.FieldSeat, seat.SeatID, "socket", seat.HerdrSocket,
		"note", seat.LostNote)
	return nil
}

// herdrSupervisorUnproved is a seat whose pane runs no seat-host of it: herdr.ErrSeatUnbound, a chat whose
// seat-host has not started yet, while the row changed inside the start window; past it, a listing failure,
// since a chat whose supervisor is gone from its pane is never hidden as "not a chat yet".
func herdrSupervisorUnproved(seat fleetdb.Seat) error {
	if clock.Real.Now().Sub(time.Unix(seat.UpdatedAt, 0)) < herdrStartGrace {
		return fmt.Errorf("seat %s %w", seat.SeatID, herdr.ErrSeatUnbound)
	}
	return fmt.Errorf("seat %s supervisor ownership unproved: its pane runs no seat-host past the %s start window",
		seat.SeatID, herdrStartGrace)
}

// ErrHerdrSeatGone marks a seat ended, replaced or moved off Herdr while it
// was read: no longer a live native seat of that read, and never its failure.
var ErrHerdrSeatGone = errors.New("ownership changed or disappeared")

// errHerdrBirthFailed: a reservation that names no pane, a birth that never finished.
var errHerdrBirthFailed = errors.New("birth failed: it names no pane")

// herdrShellGone settles a proof whose pane answered with no shell: nil once
// the seat's saved supervisor is positively dead and the answer was for the
// seat's own pane (the chat exited during this proof and Herdr still lists its
// closing pane), else the refusal. answered says the answer was for the seat's
// own pane.
func herdrShellGone(proc ProcFS, seat fleetdb.Seat, answered bool) error {
	unavailable := fmt.Errorf("seat %s ownership shell identity unavailable", seat.SeatID)
	if seat.SeatHostPID <= 0 || seat.SeatHostStart == 0 {
		return unavailable
	}
	dead, err := HerdrHostDead(proc, seat)
	if err != nil {
		return errors.Join(unavailable, err)
	}
	if !dead {
		return fmt.Errorf("%w: %w", unavailable, errHerdrShellUnread)
	}
	if answered {
		return nil
	}
	return unavailable
}

// errHerdrShellUnread: Herdr answered with no shell, or for another pane, while
// the seat's saved supervisor runs: an answer taken between two of the pane's
// processes, or for a pane id a move replaced; the listing asks once more.
var errHerdrShellUnread = errors.New("its supervisor still runs")

// ErrHerdrPaneAbsent: Herdr lists no pane holding the seat's pane or terminal.
var ErrHerdrPaneAbsent = errors.New("terminal not present in pane.list")

// currentHerdrSeat re-reads seat's durable row: ErrHerdrSeatGone when it is
// gone or no longer the same engine's native seat.
func currentHerdrSeat(ctx context.Context, db *fleetdb.Store, seat fleetdb.Seat) (fleetdb.Seat, error) {
	current, found, err := db.Seat(ctx, seat.SeatID)
	if err != nil {
		return seat, fmt.Errorf("read current ownership: %w", err)
	}
	if !found || current.Backend != nativeHerdrBackend || current.Engine != seat.Engine {
		return seat, fmt.Errorf("seat %s %w", seat.SeatID, ErrHerdrSeatGone)
	}
	return current, nil
}

// herdrProofWriteRefused judges a refused write of a proved seat by its row after
// the refusal: a row deleted since is ErrHerdrSeatGone, the seat ended during
// the proof; a row a concurrent writer changed since joins herdr.ErrOwnershipStale,
// the proof stale; an unchanged row, or a re-read that fails, keeps the
// persistence failure with its context.
func herdrProofWriteRefused(ctx context.Context, db *fleetdb.Store, seat fleetdb.Seat, refused error) error {
	failure := fmt.Errorf("persist proved seat %s: %w", seat.SeatID, errors.Join(ErrHerdrProofPersistence, refused))
	current, found, err := db.Seat(ctx, seat.SeatID)
	switch {
	case err != nil:
		return errors.Join(failure, fmt.Errorf("re-read seat %s: %w", seat.SeatID, err))
	case !found:
		return fmt.Errorf("seat %s %w", seat.SeatID, ErrHerdrSeatGone)
	case current != seat:
		return fmt.Errorf("%w: %w", failure, herdr.ErrOwnershipStale)
	}
	return failure
}

// settleHerdrProof proves seat and judges a failed proof against the seat's row as it stands after it: a
// row deleted or taken by another engine is ErrHerdrSeatGone, never the listing's failure; a row a
// concurrent writer changed (a birth stamping its supervisor, an end recording its intent) made the proof
// stale, so the current row is proved once more; an unchanged row keeps the failure.
func settleHerdrProof(
	ctx context.Context,
	db *fleetdb.Store,
	seat fleetdb.Seat,
	prove func(fleetdb.Seat) (fleetdb.Seat, bool, error),
) (fleetdb.Seat, bool, error) {
	canonical, owned, err := prove(seat)
	if err == nil || errors.Is(err, ErrHerdrSeatGone) {
		return canonical, owned, err
	}
	current, readErr := currentHerdrSeat(ctx, db, seat)
	switch {
	case errors.Is(readErr, ErrHerdrSeatGone):
		return seat, false, readErr
	case readErr != nil:
		return seat, false, errors.Join(err, readErr)
	case current == seat:
		return canonical, owned, err
	}
	return prove(current)
}

// listClosedHerdrSeat lists a seat whose pane Herdr no longer holds while its saved supervisor still runs
// (the pane was closed under it and the supervisor is on its way out) as lost for this listing, never as
// the listing's failure; the durable row retires once a later listing proves that supervisor dead.
func listClosedHerdrSeat(row *HerdrSeat, canonical fleetdb.Seat) {
	row.Err = fmt.Errorf(
		"HERDR DEAD %s: pane closed; saved supervisor %d has not exited", canonical.SeatID, canonical.SeatHostPID,
	)
	row.Seat.State = herdrSeatLost
}

// settleHerdrRow settles row's proof against its snapshot and, when the two disagree on the seat's pane,
// once more against a fresh listing of the socket: the proof reads the row and asks Herdr as they stand,
// both newer than the snapshot. A pane born since is absent from the snapshot, never from Herdr; a pane
// closed since is still in the snapshot, and Herdr refuses it.
func settleHerdrRow(
	ctx context.Context,
	db *fleetdb.Store,
	row *HerdrSeat,
	prove func(fleetdb.Seat) (fleetdb.Seat, bool, error),
) (fleetdb.Seat, bool, error) {
	canonical, owned, err := settleHerdrProof(ctx, db, row.Seat, prove)
	if !errors.Is(err, ErrHerdrPaneAbsent) && !errors.Is(err, errHerdrShellUnread) && !herdr.PaneGone(err) {
		return canonical, owned, err
	}
	directories, snapshot, probeErr := probeHerdrPanes(ctx, row.Seat.HerdrSocket)
	if probeErr != nil {
		return canonical, owned, errors.Join(err, fmt.Errorf("re-read pane.list: %w", probeErr))
	}
	row.directories, row.snapshot = directories, snapshot
	return settleHerdrProof(ctx, db, row.Seat, prove)
}
