package clock

import (
	"testing"
	"time"
)

// Not parallel: the floors are process-wide.
func TestBoundsAreRaisedToTheirFloor(t *testing.T) {
	before := SetBoundFloor(time.Minute)
	t.Cleanup(func() { SetBoundFloor(before) })
	for _, step := range []struct {
		name                  string
		change                func()
		in, wantBound, wantDB time.Duration
	}{
		{"below the floor", func() {}, time.Second, time.Minute, time.Minute},
		{"at the floor", func() {}, time.Minute, time.Minute, time.Minute},
		{"above the floor", func() {}, time.Hour, time.Hour, time.Hour},
		{"no bound stays none", func() {}, 0, 0, 0},
		{"already past stays past", func() {}, -time.Second, -time.Second, -time.Second},
		{"busy floor alone lifted", func() { SetBusyFloor(0) }, time.Second, time.Minute, time.Second},
		{"both lifted", func() { SetBoundFloor(0) }, time.Second, time.Second, time.Second},
		{"the bound floor raises both again", func() { SetBoundFloor(time.Hour) }, time.Second, time.Hour, time.Hour},
	} {
		step.change()
		if step.name == "both lifted" && DialBound(step.in) != time.Minute {
			t.Errorf(
				"%s: DialBound(%s) = %s, want the floor %s kept",
				step.name,
				step.in,
				DialBound(step.in),
				time.Minute,
			)
		}
		if bound, busy := Bound(step.in), BusyBound(step.in); bound != step.wantBound || busy != step.wantDB {
			t.Errorf("%s: Bound(%s), BusyBound = %s, %s, want %s, %s",
				step.name, step.in, bound, busy, step.wantBound, step.wantDB)
		}
	}
}
