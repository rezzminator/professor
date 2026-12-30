package hookentry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
)

// keepEndedOMPSession records on seat the chat its omp showed as it ended, so a restore resumes that one: no hook
// of pfm's follows an omp's /new, and with the terminal gone nothing names the chat any more. terminal is the pane's
// device and started the engine's start. What cannot be told leaves the recorded session.
func keepEndedOMPSession(
	ctx context.Context,
	db *fleetdb.Store,
	seat fleetdb.Seat,
	roots []string,
	terminal string,
	started time.Time,
	stderr io.Writer,
) fleetdb.Seat {
	if pfmengine.ID(seat.Engine) != pfmengine.OMP {
		return seat
	}
	// A Herdr server that stops hangs this terminal up: the record is written first.
	hangup := make(chan os.Signal, 1)
	signal.Notify(hangup, syscall.SIGHUP)
	defer signal.Stop(hangup)
	session, err := gather.EndedOMPSession(roots, terminal, started.Unix())
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal seat-host: seat %s: read the chat omp ended in: %v\n", seat.SeatID, err)
	}
	if session == "" {
		return seat
	}
	current, found, err := db.Seat(ctx, seat.SeatID)
	switch {
	case err == nil && !found, err == nil && current.SessionID == session:
		return seat
	case err == nil && !sameSeatHost(current, seat):
		err = errors.New("the seat has another supervisor")
	case err == nil:
		var moved fleetdb.Seat
		if moved, err = gather.MoveSeatSession(ctx, db, current, session); err == nil {
			return moved
		}
	}
	fmt.Fprintf(stderr, "pfm internal seat-host: seat %s: record its chat %s: %v\n", seat.SeatID, session, err)
	return seat
}
