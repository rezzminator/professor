package hookentry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// seatEngineEnded decides what an engine's end does to seat, whose binding is
// this supervisor's: a clean end no close was asked of keeps its pane as the user's shell
// (seatEndKeepsShell, seatShell), anything else closes with closeSeat's code.
func seatEngineEnded(
	ctx context.Context,
	db *fleetdb.Store,
	seat fleetdb.Seat,
	status int,
	faulted bool,
	stderr io.Writer,
	runtime config.Runtime,
) (code int) {
	next, found, err := db.Seat(ctx, seat.SeatID)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal seat-host: read ended seat: %v\n", err)
		return 1
	}
	if found {
		if run, keep := seatEndKeepsShell(ctx, db, next, status, faulted, stderr, runtime.Paths.Home); keep {
			if code, kept := seatShell(ctx, db, seat, next, run.CWD, stderr, runtime); kept {
				return code
			}
		}
	}
	return closeSeat(ctx, db, seat, status, stderr, runtime)
}

// retireEndedSeat removes the durable state of ended's seat under its conversation's lock, while it is still
// host's and no end is in flight, and reports whether it did.
func retireEndedSeat(
	ctx context.Context,
	db *fleetdb.Store,
	host, ended fleetdb.Seat,
	stderr io.Writer,
	runtime config.Runtime,
) (retired bool) {
	unlock, err := fleetdb.LockSeat(ctx, runtime.Paths, fleetdb.ConversationIdentity(ended.SessionID, ended.SeatID))
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal seat-host: lock ended seat %s: %v\n", ended.SeatID, err)
		return false
	}
	current, found, err := db.Seat(ctx, ended.SeatID)
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "pfm internal seat-host: read ended seat: %v\n", err)
	case !found || current.EndPending || !sameSeatHost(current, host):
	default:
		if err := spawn.RetireHerdrSeatRecords(ctx, db, runtime.Paths.SIDDir, current.SeatID); err != nil {
			fmt.Fprintf(stderr, "pfm internal seat-host: retire ended seat %s: %v\n", current.SeatID, err)
		} else {
			retired = true
		}
	}
	if err := unlock(); err != nil {
		fmt.Fprintf(stderr, "pfm internal seat-host: unlock ended seat %s: %v\n", ended.SeatID, err)
	}
	return retired
}

// sameSeatHost reports whether stored is still bound to host's supervisor.
func sameSeatHost(stored, host fleetdb.Seat) bool {
	return stored.SeatHostPID == host.SeatHostPID && stored.SeatHostStart == host.SeatHostStart &&
		stored.SeatHostBirth == host.SeatHostBirth
}

// closeSeat keeps the supervisor alive while an independent worker closes the
// pane, until the seat is retired or the pane hangs up. HUP is restoration, not
// end; an already pending worker owns cleanup.
func closeSeat(
	ctx context.Context,
	db *fleetdb.Store,
	seat fleetdb.Seat,
	status int,
	stderr io.Writer,
	runtimes ...config.Runtime,
) int {
	if status == 128+int(syscall.SIGHUP) {
		return status
	}
	current, found, err := db.Seat(ctx, seat.SeatID)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal seat-host: read ended seat: %v\n", err)
		return 1
	}
	if !found {
		return status
	}
	if !sameSeatHost(current, seat) {
		fmt.Fprintln(stderr, "pfm internal seat-host: ended supervisor binding changed")
		return 1
	}
	runtime, err := config.OptionalRuntime(runtimes)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal seat-host: end runtime: %v\n", err)
		return 1
	}
	// The pane may close under this host while its end is scheduled (crosschat closes a killed chat's pane
	// itself). A hangup is held until the worker runs; Herdr's kill after it cannot be, so ScheduleHerdrEnd
	// starts the worker before it records the end.
	hangup := make(chan os.Signal, 1)
	signal.Notify(hangup, syscall.SIGHUP)
	defer signal.Stop(hangup)
	if !current.EndPending {
		if err := pfmchat.ScheduleHerdrEnd(
			ctx,
			headless.Chat{Backend: current.Backend, SeatID: current.SeatID, ID: current.SessionID},
			runtime,
		); err != nil {
			if herdr.ServerStopping(err) || errors.Is(err, gather.ErrHerdrPaneAbsent) ||
				errors.Is(err, pfmchat.ErrPaneHungUp) {
				// Herdr is stopping and takes this pane with it, or a live server no longer lists
				// it (it closed), or closes it now; macOS ends the engine before the terminal hangs up.
				// That is restoration, as the hangup is: a scan retires the seat once this host is dead.
				return 128 + int(syscall.SIGHUP)
			}
			fmt.Fprintf(stderr, "pfm internal seat-host: schedule ended seat: %v\n", err)
			return 1
		}
	}
	deadline := clock.Real.NewTimer(clock.Bound(10 * time.Second))
	defer deadline.Stop()
	tick := clock.Real.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			fmt.Fprintf(stderr, "pfm internal seat-host: wait for retirement: %v\n", ctx.Err())
			return 1
		case <-hangup:
			return 128 + int(syscall.SIGHUP) // the pane is gone, and the worker retires the seat alone
		case <-deadline.C():
			fmt.Fprintln(stderr, "pfm internal seat-host: retirement unconfirmed; pending owner retained")
			return 1
		case <-tick.C():
			_, found, err := db.Seat(ctx, seat.SeatID)
			if err != nil {
				fmt.Fprintf(stderr, "pfm internal seat-host: retirement state: %v\n", err)
				return 1
			}
			if !found {
				return status
			}
		}
	}
}

// failedSeatStart preserves the durable row and recipe for diagnosis. It is not
// the normal engine-exit path: the pane remains available to show the failure.
func failedSeatStart(
	ctx context.Context,
	db *fleetdb.Store,
	seat fleetdb.Seat,
	cause error,
	stderr io.Writer,
) int {
	fmt.Fprintf(stderr, "pfm internal seat-host: seat %s: %v\n", seat.SeatID, cause)
	// Publish through UpdateSeat's binding-guarded lifecycle CAS, never wait on
	// the conversation lock.
	current, found, err := db.Seat(ctx, seat.SeatID)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal seat-host: read failed seat: %v\n", err)
		return 1
	}
	if !found || current.EndPending || current.Backend != seat.Backend || current.HerdrSocket != seat.HerdrSocket ||
		current.HerdrTerminalID != seat.HerdrTerminalID || current.Engine != seat.Engine ||
		current.SeatHostPID != seat.SeatHostPID || current.SeatHostStart != seat.SeatHostStart || current.SeatHostBirth != seat.SeatHostBirth {
		fmt.Fprintln(stderr, "pfm internal seat-host: failed supervisor binding changed")
		return 1
	}
	seat = current
	before := seat
	seat.State = seatStateFailed
	seat.LostNote = failedSeatNote(cause, current)
	seat.UpdatedAt = clock.Real.Now().Unix()
	if err := db.UpdateSeat(ctx, before, seat); err != nil {
		fmt.Fprintf(stderr, "pfm internal seat-host: record failed seat %s: %v\n", seat.SeatID, err)
	}
	return 1
}

// failedSeatNoteKept joins a failed start's cause to the note the seat held
// before it failed (a restore's loss note): a start that later succeeds keeps
// that note (startedSeatNote), never the cause.
const failedSeatNoteKept = " — before the failed start: "

// failedSeatNote is a failed start's loss note: its cause, then the note the
// seat held before its first failed start, kept across repeated failures.
func failedSeatNote(cause error, seat fleetdb.Seat) string {
	kept := seat.LostNote
	if seat.State == seatStateFailed {
		kept = startedSeatNote(seat.LostNote)
	}
	if kept == "" {
		return cause.Error()
	}
	return cause.Error() + failedSeatNoteKept + kept
}

// startedSeatNote is the loss note a failed seat keeps once its engine
// starts: the note it held before its failed start, or none.
func startedSeatNote(note string) string {
	if _, kept, found := strings.Cut(note, failedSeatNoteKept); found {
		return kept
	}
	return ""
}
