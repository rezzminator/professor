package gather

import (
	"context"
	"errors"
	"fmt"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// ReadHerdrSeat is FindHerdrSeat over the shared state opened for this read.
func ReadHerdrSeat(
	ctx context.Context,
	values paths.Values,
	id, seatID string,
) (seat fleetdb.Seat, found bool, returnErr error) {
	db := fleetdb.OpenSharedState(ctx, values)
	defer func() { returnErr = errors.Join(returnErr, db.Close()) }()
	return FindHerdrSeat(ctx, db, id, seatID)
}

// FindHerdrSeat is the native seat recorded for seatID when it is given, else
// for the session or seat id, over a shared state its caller holds open. A
// seat of another backend or another chat is not found; an omp seat given by
// its seat id is found whatever session it records, since a read-only listing
// names the one omp moved to before any writes it (FollowOMPSeats).
func FindHerdrSeat(
	ctx context.Context,
	db *fleetdb.Store,
	id, seatID string,
) (seat fleetdb.Seat, found bool, returnErr error) {
	if seatID != "" {
		seat, found, returnErr = db.Seat(ctx, seatID)
	} else {
		seat, found, returnErr = db.SeatBySession(ctx, id)
		if returnErr == nil && !found && id != "" {
			seat, found, returnErr = db.Seat(ctx, id)
		}
	}
	named := seat.SessionID == id || seat.SeatID == id ||
		seatID != "" && pfmengine.ID(seat.Engine) == pfmengine.OMP
	if returnErr == nil && found && (seat.Backend != nativeHerdrBackend || !named) {
		found = false
	}
	return seat, found, returnErr
}

// StampHerdrHost records the kernel birth of a supervisor at its trusted bind.
// It does not itself authorize a pane mutation.
func StampHerdrHost(proc ProcFS, seat *fleetdb.Seat, pid int) error {
	stat, err := proc.Stat(pid)
	if err != nil {
		return fmt.Errorf("stamp seat host %d: %w", pid, err)
	}
	if stat.StartTime == 0 {
		return fmt.Errorf("stamp seat host %d: missing kernel birth", pid)
	}
	seat.SeatHostPID = pid
	seat.SeatHostStart = stat.StartTime
	seat.SeatHostBirth = 0
	if birther, ok := proc.(ProcBirth); ok {
		birth, err := birther.Birth(pid)
		if err != nil {
			return fmt.Errorf("stamp seat host wall birth: %w", err)
		}
		seat.SeatHostBirth = birth
	}
	return nil
}
