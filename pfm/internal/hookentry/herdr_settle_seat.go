package hookentry

import (
	"errors"
	"fmt"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/herdr"
)

// A native seat hook that a slow Herdr kept from proving or reaching its pane
// has no pane it last reached to re-send to, or none it can trust. `settle
// seat` delivers its event again through the seat: it names the seat the hook
// resolved and proves it afresh, and a newer event supersedes it. A slow Herdr
// is then no reporter error; one that never answers ends in the settle
// process's give-up, and a refused or absent socket is an error at once.

// herdrSeatDelivery is what a reporter run knows of delivering its event again.
type herdrSeatDelivery struct {
	// carried marks that nothing is left for this run to deliver: a settle
	// process was started for it, or the event changes nothing.
	carried bool
	// seatID is the native seat this run resolved; replaying marks the settle
	// process delivering that seat's event again.
	seatID    string
	replaying bool
	// seatSession is the session the seat held when the hook resolved it.
	seatSession string
}

// replayedSeat is the seat a settle process names: the hook's process tree,
// which proved it, is gone.
func (reporter *herdrReporter) replayedSeat(seats []fleetdb.Seat) (fleetdb.Seat, bool) {
	for i := range seats {
		if seats[i].SeatID == reporter.seatID {
			return seats[i], true
		}
	}
	return fleetdb.Seat{}, false
}

// superseded reports whether a replayed event's chat is over: its seat is gone,
// or holds a session neither the event's own nor the one the hook met there.
func (reporter *herdrReporter) superseded(seat fleetdb.Seat, found bool, payload herdrPayload) bool {
	return reporter.replaying &&
		(!found || seat.SessionID != reporter.seatSession && seat.SessionID != payload.SessionID)
}

// resolvedSeat notes the seat a stalled delivery is replayed to, and reports
// whether the hook is another engine's nested under it, which reports nothing:
// judged before Herdr can stall it, as a settle process has no ancestry to prove
// the nesting by.
func (reporter *herdrReporter) resolvedSeat(proc gather.ProcFS, seat fleetdb.Seat) (nested bool) {
	if seat.Engine == string(reporter.options.engine) {
		reporter.seatID, reporter.seatSession = seat.SeatID, seat.SessionID
		return false
	}
	nested, err := reporter.foreignNativeReporter(proc, seat)
	return nested && err == nil // any other mismatch is named past the seat's proof
}

// replayedPrompt is what a replay keeps of a prompt: the mark that it was a task
// notification's, so the user re-sent nothing.
func replayedPrompt(prompt string) string {
	if strings.HasPrefix(prompt, taskNotificationPrompt) {
		return taskNotificationPrompt
	}
	return ""
}

// failOpen names the error a hook run ends on: INFO when only the chat's tmux
// server is gone, or when Herdr only stalled and the event is carried to a
// settle process, else a reporter error.
func (reporter *herdrReporter) failOpen(payload herdrPayload, err error) {
	if gather.OnlyServerGone(err) {
		reporter.note("pfm internal herdr-state %s: seat gone: %v", reporter.options.event, err)
		return
	}
	err = withoutSeatGone(err)
	if herdr.Stalled(err) && !reporter.carried && reporter.seatID != "" {
		err = errors.Join(err, reporter.settleSeatLater(payload))
	}
	const row = "pfm internal herdr-state %s: %v (fail-open)"
	// A pane Herdr no longer lists at the chat's end is a pane that closed.
	closed := reporter.options.event == herdr.EventEnd &&
		gather.EveryCause(err, func(cause error) bool { return errors.Is(cause, gather.ErrHerdrPaneAbsent) })
	// A report typed by hand is a note only when nothing else failed beside it.
	unrecorded := gather.EveryCause(err, func(cause error) bool { return errors.Is(cause, errNoSeatRecords) })
	if closed || unrecorded || reporter.carried && onlyStalls(err) {
		reporter.note(row, reporter.options.event, err)
		return
	}
	reporter.warn(row, reporter.options.event, err)
}

// settleSeatLater starts `settle seat` with the state the event recorded, or
// plans where it records none.
func (reporter *herdrReporter) settleSeatLater(payload herdrPayload) error {
	if reporter.deps.spawn == nil || reporter.options.event.FiredByTmux() {
		return nil
	}
	var stored herdrStored
	seq := reporter.seq
	if reporter.activity != nil && reporter.options.event != herdr.EventEnd {
		stored, seq = reporter.activity.Stored, reporter.activity.Stored.Seq
	} else {
		action := reporter.plan(payload)
		switch {
		case action != nil:
			stored, stored.Seq = action.stored, 0
		case reporter.options.event != herdr.EventStart:
			reporter.carried = true // the event changes no state
			return nil
		}
		// A start that changes none (a compaction, a fork) still binds its session to the seat.
		stored.MainSeq = reporter.fired
	}
	reporter.seq = seq
	return reporter.spawnSettle(herdrSettleSeat, stored, payload, reporter.seatID, reporter.seatSession,
		herdrEngineFlag, string(reporter.options.engine), string(reporter.options.event))
}

// settleSeat delivers the event of seq again through its seat, under the
// session's activity lock, unless a newer event has recorded its state.
func (reporter *herdrReporter) settleSeat(seq uint64, stored herdrStored, payload herdrPayload) (bool, error) {
	ctx, cancel := reporter.deadlineContext()
	defer cancel()
	var state herdrActivity
	recorded := reporter.options.engine == pfmengine.Claude && payload.SessionID != "" && reporter.deps.lockDir != ""
	if recorded {
		unlock, err := reporter.lock(ctx, reporter.activityKey(payload.SessionID))
		if err != nil {
			return reporter.settled(err)
		}
		defer unlock()
		if state, err = reporter.readActivity(payload.SessionID); err != nil {
			return reporter.settled(err)
		}
		if state.Stored.Seq > seq || stored.Seq != 0 && state.Stored.Seq != seq {
			return true, nil
		}
		recorded = stored.Seq != 0
	}
	reporter.seq, reporter.activity, reporter.activityAction = seq, nil, nil
	if recorded {
		reporter.activity = &state
	}
	if reporter.options.event != herdr.EventEnd && stored.State != "" {
		reporter.activityAction = &herdrAction{stored: stored}
		if recorded {
			reporter.activityAction.stored = state.Stored
		}
	}
	err := reporter.run(ctx, payload)
	if recorded {
		if writeErr := reporter.writeActivity(payload.SessionID, state); writeErr != nil {
			return reporter.settled(errors.Join(err, writeErr))
		}
	}
	if herdr.Stalled(err) {
		return false, err
	}
	return reporter.settled(err)
}

// onlyStalls reports whether every error joined in err is a call that ran past
// its deadline, so no other fault hides behind a slow Herdr.
func onlyStalls(err error) bool { return gather.EveryCause(err, herdr.Stalled) }

// retrying names one settle attempt's failure: a stall is expected under load
// and retried, so only the give-up makes it a reporter error.
func (reporter *herdrReporter) retrying(what string, err error) {
	if onlyStalls(err) {
		reporter.note("%s (retrying): %v", what, err)
		return
	}
	reporter.warn("%s (retrying): %v", what, err)
}

// fault is note for a stall the run works around, warn for any other failure;
// err is the format's last argument's cause.
func (reporter *herdrReporter) fault(err error, format string, args ...any) {
	if onlyStalls(err) {
		reporter.note(format, args...)
		return
	}
	reporter.warn(format, args...)
}

// note writes one expected-outcome line to stderr and the session's log as
// INFO, which doctor never counts.
func (reporter *herdrReporter) note(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	fmt.Fprintln(reporter.stderr, message)
	if reporter.deps.logInfo == nil {
		return
	}
	session := reporter.session
	if session == "" {
		session = herdrNoSession
	}
	if err := reporter.deps.logInfo(session, reporter.deps.now(), message); err != nil {
		fmt.Fprintf(reporter.stderr, "pfm internal herdr-state %s: log info: %v\n", reporter.options.event, err)
	}
}
