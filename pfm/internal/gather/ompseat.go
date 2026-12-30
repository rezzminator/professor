package gather

import (
	"context"
	"errors"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// FollowOMPSeats gives each live omp seat among seats, in place, the session its engine shows now: /new moves the
// chat on, and no hook tells pfm so. A listing that may write records it on the seat. A seat whose session cannot
// be told keeps the recorded one. The errors name what could not be read or recorded.
func FollowOMPSeats(ctx context.Context, values paths.Values, seats []HerdrSeat, readOnly bool) []error {
	hosts := make(map[int]*HerdrSeat)
	for index := range seats {
		if seat := &seats[index]; seat.Err == nil && seat.Seat.State == herdrSeatLive && seat.Seat.SeatHostPID > 0 &&
			pfmengine.ID(seat.Seat.Engine) == pfmengine.OMP {
			hosts[seat.Seat.SeatHostPID] = seat
		}
	}
	if len(hosts) == 0 {
		return nil
	}
	return moveOMPSeats(ctx, NewProcFS(values.ProcRoot), values.Roots[pfmengine.OMP], hosts,
		func(seat fleetdb.Seat, session string) (moved fleetdb.Seat, err error) {
			if readOnly {
				return seatOfSession(seat, session), nil
			}
			db := fleetdb.OpenSharedState(ctx, values)
			defer func() { err = errors.Join(err, db.Close()) }()
			return MoveSeatSession(ctx, db, seat, session)
		})
}

// moveOMPSeats is FollowOMPSeats over proc, hosts being the seats by their supervisor's pid. The engine is its
// supervisor's own child.
func moveOMPSeats(
	ctx context.Context,
	proc ProcFS,
	roots []string,
	hosts map[int]*HerdrSeat,
	move func(seat fleetdb.Seat, session string) (fleetdb.Seat, error),
) (errs []error) {
	cmdlines, err := processCmdlines(proc)
	if err != nil {
		return []error{fmt.Errorf("list processes for the omp seats: %w", err)}
	}
	for _, pid := range sortedPIDs(cmdlines) {
		argv := cmdlines[pid]
		// The seat host starts its engine under the engine's own name, whatever binary it runs.
		if ctx.Err() != nil || !IsOMPCommand(argv) || !pfmengine.OMPOpensScreen(argv[1:]) {
			continue
		}
		stat, err := proc.Stat(pid)
		if err != nil {
			continue // ended since the listing
		}
		seat := hosts[stat.ParentPID]
		if seat == nil {
			continue
		}
		links, linksErr := proc.FDLinks(pid)
		session, err := ShownOMPSession(proc, roots, pid, links)
		if session == "" {
			if err = errors.Join(linksErr, err); err != nil {
				errs = append(errs, fmt.Errorf("omp seat %s: read the chat it shows: %w", seat.Seat.SeatID, err))
			}
			continue
		}
		if session == seat.Seat.SessionID {
			continue
		}
		moved, err := move(seat.Seat, session)
		if err != nil {
			errs = append(errs, fmt.Errorf("omp seat %s: record its chat %s: %w", seat.Seat.SeatID, session, err))
		}
		seat.Seat = moved
	}
	return errs
}

// EndedOMPSession is the session an omp that began at birth, in epoch seconds, left on the terminal tty: its open
// files are gone with it, omp's note for that terminal stays. "" is a terminal no note of that omp names.
func EndedOMPSession(roots []string, tty string, birth int64) (string, error) {
	return newOMPNames(roots, nil).terminalNote(tty, birth)
}

// seatOfSession is seat showing session. The name it had was the chat's it left, whose own session file keeps it.
func seatOfSession(seat fleetdb.Seat, session string) fleetdb.Seat {
	if seat.SessionID != "" {
		seat.Name = ""
	}
	seat.SessionID = session
	return seat
}

// MoveSeatSession records session, the chat seat's engine moved to, and hands it the space the seat's chat wore.
// The seat it returns names session even when that could not be recorded.
func MoveSeatSession(
	ctx context.Context, db *fleetdb.Store, seat fleetdb.Seat, session string,
) (fleetdb.Seat, error) {
	moved := seatOfSession(seat, session)
	moved.UpdatedAt = clock.Real.Now().Unix()
	if err := db.UpdateSeat(ctx, seat, moved); err != nil {
		return moved, err
	}
	if seat.SessionID == "" {
		return moved, nil
	}
	_, err := db.CarrySpace(ctx, seat.SessionID, session, moved.UpdatedAt)
	return moved, err
}
