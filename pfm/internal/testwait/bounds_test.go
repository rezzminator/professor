package testwait

import (
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

// Not parallel: the floors are process-wide.
func TestExactBoundsLiftTheFloorsForOneTest(t *testing.T) {
	before := clock.SetBoundFloor(time.Minute)
	t.Cleanup(func() { clock.SetBoundFloor(before) })
	for _, lift := range []struct {
		name            string
		lift            func(testing.TB)
		bound, busyWait time.Duration
	}{
		{"every bound", ExactBounds, time.Second, time.Second},
		{"the busy timeout alone", ExactBusyTimeout, time.Minute, time.Second},
	} {
		t.Run(lift.name, func(t *testing.T) {
			lift.lift(t)
			if bound, busy := clock.Bound(time.Second), clock.BusyBound(time.Second); bound != lift.bound ||
				busy != lift.busyWait {
				t.Errorf("Bound, BusyBound = %s, %s, want %s, %s", bound, busy, lift.bound, lift.busyWait)
			}
		})
		if bound, busy := clock.Bound(time.Second), clock.BusyBound(time.Second); bound != time.Minute ||
			busy != time.Minute {
			t.Errorf("after %s: Bound, BusyBound = %s, %s, want both floors back", lift.name, bound, busy)
		}
	}
}
