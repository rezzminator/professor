package herdr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

// The blinker's cadence. Re-reading the tab observations (the fleet scan
// behind TabProvider) is the costly part of a paint, so a tick re-reads them
// only when a hook-fired painter nudged the blinker, its TabProbe reports a
// change no hook announces (a transcript-only failed turn, an engine that
// died, the tab status setting), or idleRefresh passed since the last fresh
// read; only a nudge and idleRefresh read fresh, a probed change lets the
// provider reuse what it saw unchanged. Between reads an animated tab advances
// from the observations already read, the sidebar repaints only while anything
// is blocked or done, and an idle tick does no work beyond its stat calls and
// its probe. A cancelled painter not handedOver restores within restoreBudget.
const (
	idleRefresh   = time.Minute
	restoreBudget = 3 * time.Second
)

// indicatorCadence is the blinker's tick state; a zero duration means its
// default.
type indicatorCadence struct {
	// owner reads the start identity of the Herdr server that owns the
	// blinker; nil reads the painter's serverStart, else the socket's mtime.
	owner         func() (int64, error)
	start         int64
	startKnown    bool
	idleRefresh   time.Duration
	restoreBudget time.Duration
	lastScan      time.Time // the last fresh read
	fresh         bool      // the tick's read is fresh
	lastBlocked   bool
	nudgeFailed   bool
	probeFailed   bool
}

// blink repaints on every half-second boundary until nothing is blocked or done
// and no tab is decorated. A cancelled context ends it cleanly;
// maxPaintFailures failed repaints in a row, or a Herdr stalling for maxPaintStall, end it with the last error. A tick
// that finds the socket's stop marker, or its record gone (ClearIndicators:
// pfm's Herdr theme is off), clears the indicators and stops the blinker,
// stopped true. A tick that finds its owner gone (the socket removed, taken by
// a new Herdr server, or refusing connections) stops it, stopped true, with
// nothing to clear. Every failure is written to stderr as it happens, a stall when it begins.
func (painter *indicatorPainter) blink(ctx context.Context) (stopped bool, err error) {
	failures := 0
	painter.startCadence()
	if !painter.stalledSince.IsZero() {
		painter.cadence.lastScan = time.Time{} // the paint that stalled read nothing
	}
	for {
		wait := blinkHalfPeriod - time.Duration(painter.clock.Now().UnixNano())%blinkHalfPeriod
		if err := painter.clock.Sleep(ctx, wait); err != nil {
			return false, nil // Sleep ends early only when ctx is done
		}
		stop := !painter.recorded()
		if !stop {
			marked, err := painter.stopMarked()
			if err != nil {
				painter.logf("%v", err)
				return true, err
			}
			stop = marked
		}
		if stop {
			if err := painter.clear(ctx); err != nil {
				return true, painter.failed(err)
			}
			return true, nil
		}
		if painter.ownerGone() {
			return true, nil
		}
		scan, due := painter.tickDue(ctx)
		if !due {
			continue
		}
		blocked, _, err := painter.paintFrom(ctx, scan, painter.cadence.fresh)
		if err != nil {
			if ctx.Err() != nil {
				return false, nil
			}
			if Stalled(err) {
				// Herdr is slow, not gone: the next tick repaints, and only a stall
				// lasting maxPaintStall is a reporter error.
				if painter.stalledSince.IsZero() {
					painter.stalledSince = painter.clock.Now()
					painter.infof("%v (Herdr stalled; repainted at the next tick)", err)
				}
				if painter.clock.Now().Sub(painter.stalledSince) < maxPaintStall {
					if painter.ownerGone() {
						return true, nil
					}
					painter.cadence.lastScan = time.Time{}
					continue
				}
				painter.logf("herdr indicators: blinker on socket %s gave up: Herdr answered no repaint for %s: %v",
					painter.socket, maxPaintStall, err)
				return false, fmt.Errorf("herdr indicators: blinker on socket %s gave up on a stalled Herdr: %w",
					painter.socket, err)
			}
			painter.stalledSince = time.Time{}
			if painter.failed(err) == nil {
				return true, nil
			}
			if errors.Is(err, syscall.ECONNREFUSED) {
				_, _ = fmt.Fprintf(painter.stderr,
					"herdr indicators: blinker on socket %s stops: its Herdr server refuses connections\n",
					painter.socket)
				return true, nil
			}
			if painter.ownerGone() {
				return true, nil
			}
			painter.cadence.lastScan = time.Time{} // the failed tick's read is retried at the next
			failures++
			if failures >= maxPaintFailures {
				painter.logf("herdr indicators: blinker on socket %s gave up after %d failed repaints in a row",
					painter.socket, failures)
				return false, fmt.Errorf(
					"herdr indicators: blinker on socket %s gave up after %d failed repaints in a row: %w",
					painter.socket,
					failures,
					err,
				)
			}
			continue
		}
		if scan && painter.cadence.fresh {
			painter.cadence.lastScan = painter.clock.Now()
		}
		failures, painter.stalledSince = 0, time.Time{}
		if !blocked && !painter.hasDone && !painter.hasTabs {
			return false, nil
		}
	}
}

// startCadence starts the blinker's ticks: the paint just made read the tabs,
// and the owner's start identity is the one the socket holds now.
func (painter *indicatorPainter) startCadence() {
	painter.cadence.lastScan = painter.clock.Now()
	painter.cadence.startKnown = false
	painter.ownerGone()
}

// tickDue says whether this tick paints (due) and whether it re-reads the tab
// observations (scan), fresh when nudged or due. A painter without a tab
// provider paints every tick.
func (painter *indicatorPainter) tickDue(ctx context.Context) (scan, due bool) {
	if painter.tabs == nil {
		return false, true
	}
	refresh := painter.cadence.idleRefresh
	if refresh <= 0 {
		refresh = idleRefresh
	}
	painter.cadence.fresh = painter.takeNudge() || painter.clock.Now().Sub(painter.cadence.lastScan) >= refresh
	scan = painter.cadence.fresh || painter.tabsChangedSinceScan(ctx)
	return scan, scan || painter.cadence.lastBlocked || painter.hasDone || painter.tabsAnimate()
}

// tabsChangedSinceScan asks the painter's TabProbe whether the inputs behind
// the last tab observations changed; no probe says no. A probe that fails is
// named once while it lasts and reads as a change, so the tick re-reads the
// tabs and the scan names what it finds.
func (painter *indicatorPainter) tabsChangedSinceScan(ctx context.Context) bool {
	if painter.tabsChanged == nil {
		return false
	}
	changed, err := painter.tabsChanged(ctx, painter.socket)
	if err == nil {
		painter.cadence.probeFailed = false
		return changed
	}
	if ctx.Err() != nil {
		return false // the next sleep ends the blinker
	}
	if !painter.cadence.probeFailed {
		painter.cadence.probeFailed = !Stalled(err) // a stall is named at each tick it lasts, as INFO
		painter.reportf(ctx, err, "herdr indicators: probe the tabs of socket %s: %v (re-reading them)",
			painter.socket, err)
	}
	return true
}

// ownerGone says whether the Herdr server the blinker started under is gone:
// its socket file removed, or replaced by a new server's. The first identity
// read is the start; an identity that cannot be read otherwise never stops
// the blinker. The reason is written to stderr.
func (painter *indicatorPainter) ownerGone() bool {
	id, err := painter.ownerIdentity()
	cadence := &painter.cadence
	var reason string
	switch {
	case !cadence.startKnown:
		if err == nil {
			cadence.start, cadence.startKnown = id, true
		}
		return false
	case errors.Is(err, os.ErrNotExist):
		reason = "its socket is gone"
	case err == nil && id != cadence.start:
		reason = "a new Herdr server took its socket"
	default:
		return false
	}
	_, _ = fmt.Fprintf(painter.stderr, "herdr indicators: blinker on socket %s stops: %s\n", painter.socket, reason)
	return true
}

func (painter *indicatorPainter) ownerIdentity() (int64, error) {
	read := painter.cadence.owner
	if read == nil {
		read = painter.serverStart
	}
	if read == nil {
		return ServerStart(painter.socket)
	}
	return read()
}

// restoreContext bounds the restore a cancelled painter makes: it outlives the
// cancellation by restoreBudget at most.
func (painter *indicatorPainter) restoreContext(ctx context.Context) (context.Context, context.CancelFunc) {
	budget := painter.cadence.restoreBudget
	if budget <= 0 {
		budget = restoreBudget
	}
	return clock.WithTimeout(context.WithoutCancel(ctx), painter.clock, budget)
}
