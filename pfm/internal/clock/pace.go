package clock

import (
	"context"
	"time"
)

// paceStep is the first look at Wake inside an interval and the first short
// interval after it fired. The looks double to paceStepMax, growing on from one
// interval to the next, and to paceStepLong once a wait has lasted paceLong: a
// long wait ends a little later and costs two looks a second.
const (
	paceStep     = 25 * time.Millisecond
	paceStepMax  = 200 * time.Millisecond
	paceLong     = 3 * time.Second
	paceStepLong = 500 * time.Millisecond
)

// Pace is the wait between two checks of a polling loop: Every, ended early by
// Wake. A check that costs a process or a socket request stays Every apart, as
// a flat poll has it, while Wake looks at the one cheap fact that ends the
// wait (a pid gone, a row changed) in between.
type Pace struct {
	Clock Clock
	Every time.Duration
	// Wake says the event has happened. It fires once: Next then forgets it, so
	// a check that still reads the old state polls on and never spins. nil
	// waits every interval out.
	Wake  func() bool
	short time.Duration
	// look is the last wait before a look at Wake, looked all of them together.
	look, looked time.Duration
}

// Next waits for the loop's next check. full is false when the interval was cut
// short: a loop bounded by a count of checks counts the full ones alone, so its
// time budget stays Every times that count.
func (pace *Pace) Next(ctx context.Context) (full bool, err error) {
	if short := pace.short; short > 0 {
		if pace.short = short * 2; short < pace.Every {
			return false, pace.Clock.Sleep(ctx, short)
		}
		pace.short = 0
	}
	if pace.Wake == nil || pace.Every <= 0 {
		return true, pace.Clock.Sleep(ctx, pace.Every)
	}
	left := pace.Every
	for left > 0 {
		longest := paceStepMax
		if pace.looked >= paceLong {
			longest = paceStepLong
		}
		pace.look = min(max(pace.look*2, paceStep), longest)
		wait := min(pace.look, left)
		if err := pace.Clock.Sleep(ctx, wait); err != nil {
			return false, err
		}
		left -= wait
		pace.looked += wait
		if pace.Wake() {
			pace.Wake, pace.look, pace.looked = nil, 0, 0
			pace.Hurry(paceStep)
			return left <= 0, nil
		}
	}
	return true, nil
}

// Hurry makes the next intervals short ones, from first and doubling until
// they reach Every: the event is close, or its trace is about to show.
func (pace *Pace) Hurry(first time.Duration) { pace.short = first }
