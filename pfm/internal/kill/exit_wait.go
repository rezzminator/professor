package kill

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/gather"
)

// paneGoneWake is pollPaneGone's wake: the exit of the pane's process. A pane
// whose process cannot be read has none and is polled at the full interval.
func paneGoneWake(
	ctx context.Context, tmux TmuxClient, proc gather.ProcFS, socketPath, paneID string,
) (func() bool, error) {
	pid, err := tmux.PaneProcess(ctx, socketPath, paneID)
	if err != nil {
		return nil, fmt.Errorf("read the process of pane %s: %w", paneID, err)
	}
	return gather.GoneWake(proc, pid), nil
}

// pollPaneGone asks tmux up to attempts times, waiting every between checks
// (less once wake fired, which spends no attempt),
// whether paneID is still on socketPath. probeErr carries the last "could not
// ask" failure — never folded into landed, because a transient tmux error
// must not be read as a pane that already closed (the same distinction
// TmuxClient.PaneExists documents) — joined with any error alive returned.
// alive, when set, runs on each poll that saw the pane still there. Both
// Finisher.Run's graceful-close window and Manager.ConfirmExit's bounded
// caller-side check share this one loop so "is it actually gone yet" has
// exactly one implementation.
func pollPaneGone(
	ctx context.Context,
	tmux TmuxClient,
	socketPath, paneID string,
	attempts int,
	every time.Duration,
	waits clock.Clock,
	wake func() bool,
	alive func(context.Context) error,
) (landed bool, probeErr, waitErr error) {
	var aliveErr error
	pace := clock.Pace{Clock: cmp.Or(waits, clock.Real), Every: every, Wake: wake}
	// A wake comes from a read of the chat a moment ago, so the first round need
	// not ask again; and a chat whose process ended shows no dialog to answer.
	seen, ended := wake != nil && attempts > 1, false
	for attempt := 0; attempt < attempts; {
		exists, err := seen, error(nil)
		if !seen {
			exists, err = tmux.PaneExists(ctx, socketPath, paneID)
		}
		seen = false
		switch {
		case err != nil:
			probeErr = err
		case !exists:
			return true, nil, nil
		case alive != nil && !ended:
			if err := alive(ctx); err != nil {
				aliveErr = err
			}
		}
		if attempt == attempts-1 {
			break
		}
		full, err := pace.Next(ctx)
		if err != nil {
			return false, probeErr, err
		}
		if ended = !full; full {
			attempt++
		}
	}
	return false, errors.Join(probeErr, aliveErr), nil
}
