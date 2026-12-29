package mockengine

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

// mockClock is the clock a controlled mock runs on: a clock.Fake only the test moves, which tells the control
// reader each time a wait is armed on it, so a `next` steps to the wait the mock is parked on. The embedded
// Fake holds the mock's own timed acts; the bounds it enforces on its children (clockBound) run on a second
// one, which only Advance moves: a `next` never ends a hook that is merely slow.
type mockClock struct {
	*clock.Fake
	bounds *clock.Fake
	armed  chan struct{}
	// moving keeps a wait from being armed between the two clocks' advances: a bound a woken goroutine arms
	// there would count from before the advance and pass at once.
	moving sync.Mutex
	// between runs inside an Advance, the timed acts moved and the bounds not yet: a test arms a bound there.
	between func()
	// onArm runs at each wait armed, before it is signalled: the mock opens its control FIFO there.
	onArm func()
}

func newMockClock() *mockClock {
	now := time.Now()
	return &mockClock{Fake: clock.NewFake(now), bounds: clock.NewFake(now), armed: make(chan struct{}, 1)}
}

func (clk *mockClock) arm() {
	if clk.onArm != nil {
		clk.onArm()
	}
	select {
	case clk.armed <- struct{}{}:
	default:
	}
}

func (clk *mockClock) NewTimer(d time.Duration) clock.Timer {
	clk.moving.Lock()
	timer := clk.Fake.NewTimer(d)
	clk.moving.Unlock()
	clk.arm()
	return timer
}

func (clk *mockClock) NewTicker(d time.Duration) clock.Ticker {
	clk.moving.Lock()
	ticker := clk.Fake.NewTicker(d)
	clk.moving.Unlock()
	clk.arm()
	return ticker
}

// newBound is NewTimer for a bound: Advance alone reaches it.
func (clk *mockClock) newBound(d time.Duration) clock.Timer {
	clk.moving.Lock()
	timer := clk.bounds.NewTimer(d)
	clk.moving.Unlock()
	clk.arm()
	return timer
}

// Advance moves the mock's timed acts and its bounds alike by d.
func (clk *mockClock) Advance(d time.Duration) {
	clk.moving.Lock()
	defer clk.moving.Unlock()
	clk.Fake.Advance(d)
	if clk.between != nil {
		clk.between()
	}
	clk.bounds.Advance(d)
}

func (clk *mockClock) After(d time.Duration) <-chan time.Time {
	return clk.NewTimer(d).C()
}

// Sleep stops its timer when ctx ends first, so a cancelled sleep is never a wait `next` steps to.
func (clk *mockClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := clk.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C():
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// next moves the clock to its earliest armed timed act, first waiting until one is armed, and no bound with it;
// false once done closes.
func (clk *mockClock) next(done <-chan struct{}) (time.Duration, bool) {
	for {
		if due, ok := clk.NextDue(); ok {
			due = max(due, 0)
			clk.Fake.Advance(due)
			return due, true
		}
		select {
		case <-clk.armed:
		case <-done:
			return 0, false
		}
	}
}

// errBoundPassed is the cause a clockBound context ends with once its clock passes the bound.
var errBoundPassed = errors.New("the bound passed on the mock's clock")

// clockBound is context.WithTimeout on clk: what the real engine enforces (a hook's timeout, a statusline
// run's abort) passes on the mock's clock, so only the test's Advance ends it.
func clockBound(ctx context.Context, clk clock.Clock, bound time.Duration) (context.Context, context.CancelFunc) {
	bounded, cancel := context.WithCancelCause(ctx)
	var timer clock.Timer
	if mock, controlled := clk.(*mockClock); controlled {
		timer = mock.newBound(bound)
	} else {
		timer = clk.NewTimer(bound)
	}
	go func() {
		select {
		case <-timer.C():
			cancel(errBoundPassed)
		case <-bounded.Done():
		}
	}()
	return bounded, func() {
		timer.Stop()
		cancel(context.Canceled)
	}
}

// boundPassed reports whether a clockBound context ended because its bound passed.
func boundPassed(bounded context.Context) bool {
	return errors.Is(context.Cause(bounded), errBoundPassed)
}
