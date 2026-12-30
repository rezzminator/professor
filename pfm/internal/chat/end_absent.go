package chat

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const (
	terminalGoneLimit = 20 * time.Second
	terminalGoneEvery = 100 * time.Millisecond
)

// endClock paces awaitTerminalAbsent; tests step it.
var endClock clock.Clock = clock.Real

// awaitTerminalAbsent is endedTerminalAbsent for the end worker, the only one left to finish an end: a
// supervisor can be dead while Herdr still lists the pane it is closing, and a worker that gave up on that
// one look left an end nobody finishes. It looks again until the terminal is gone or the limit passes; a
// failure to look is returned at once.
func awaitTerminalAbsent(ctx context.Context, seat fleetdb.Seat, values paths.Values) (bool, error) {
	deadline := endClock.Now().Add(terminalGoneLimit)
	for {
		absent, err := endedTerminalAbsent(ctx, seat, values)
		if err != nil || absent || !endClock.Now().Before(deadline) {
			return absent, err
		}
		if err := endClock.Sleep(ctx, terminalGoneEvery); err != nil {
			return false, fmt.Errorf("wait for the ended terminal of %s to go: %w", seat.SeatID, err)
		}
	}
}

// endedTerminalAbsent reports whether Herdr lists seat's terminal no more, in one look.
func endedTerminalAbsent(ctx context.Context, seat fleetdb.Seat, values paths.Values) (bool, error) {
	if seat.HerdrTerminalID == "" {
		if seat.SeatHostPID == 0 {
			return gather.HerdrSeatRetired(ctx, gather.NewProcFS(values.ProcRoot), seat)
		}
		return false, errors.New("pending seat has no terminal identity")
	}
	listed, err := gather.HerdrTerminalListed(ctx, seat.HerdrSocket, seat.HerdrTerminalID)
	if err != nil {
		return false, fmt.Errorf("confirm ended terminal: %w", err)
	}
	return !listed, nil
}
