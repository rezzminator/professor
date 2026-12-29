package clock

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// steppedClock moves on by each Sleep and records it.
type steppedClock struct {
	*Fake
	slept []time.Duration
}

func (step *steppedClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	step.slept = append(step.slept, d/time.Millisecond)
	step.Advance(d)
	return nil
}

// TestPaceWaitsOutItsIntervalUnlessWoken: every interval is one full check,
// Wake cuts one short once, and the short checks after it double back to Every
// without counting as full.
func TestPaceWaitsOutItsIntervalUnlessWoken(t *testing.T) {
	split := []time.Duration{25, 50, 100, 200, 200, 200, 200, 25}
	steady := []time.Duration{200, 200, 200, 200, 200}
	after := []time.Duration{25, 50, 100, 200, 400, 800, 1000}
	for _, row := range []struct {
		name  string
		every time.Duration
		// wakeAt is how far into the run the event happens; below 0 there is no Wake.
		wakeAt, hurry time.Duration
		slept         []time.Duration
		full          []bool
	}{
		{name: "no wake", every: time.Second, wakeAt: -1, slept: []time.Duration{1000, 1000}, full: []bool{true, true}},
		{name: "a wake that never comes", every: time.Second, wakeAt: time.Hour, slept: slices.Concat(split, steady, steady, []time.Duration{400, 500, 100, 500, 500}), full: []bool{true, true, true, true, true}},
		{
			name: "woken inside the interval", every: time.Second, wakeAt: 100 * time.Millisecond,
			slept: slices.Concat([]time.Duration{25, 50, 100}, after),
			full:  []bool{false, false, false, false, false, false, false, true},
		},
		{
			name: "woken as the interval ends", every: time.Second, wakeAt: time.Second,
			slept: slices.Concat(split, []time.Duration{25}), full: []bool{true, false},
		},
		{name: "already happened", every: time.Second, slept: []time.Duration{25, 25}, full: []bool{false, false}},
		{name: "no interval", wakeAt: time.Hour, slept: []time.Duration{0, 0}, full: []bool{true, true}},
		{
			name: "hurried from the start", every: time.Second, wakeAt: -1, hurry: 200 * time.Millisecond,
			slept: []time.Duration{200, 400, 800, 1000, 1000}, full: []bool{false, false, false, true, true},
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			start := time.Unix(0, 0)
			step := &steppedClock{Fake: NewFake(start)}
			pace := Pace{Clock: step, Every: row.every}
			if row.wakeAt >= 0 {
				pace.Wake = func() bool { return step.Now().Sub(start) >= row.wakeAt }
			}
			pace.Hurry(row.hurry)
			var full []bool
			for range row.full {
				whole, err := pace.Next(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				full = append(full, whole)
			}
			if !slices.Equal(step.slept, row.slept) || !slices.Equal(full, row.full) {
				t.Fatalf("slept %d ms full %v, want %d ms full %v", step.slept, full, row.slept, row.full)
			}
		})
	}
	ended, end := context.WithCancel(context.Background())
	end()
	for name, pace := range map[string]Pace{
		"plain": {}, "watching": {Every: time.Second, Wake: func() bool { return true }}, "short": {Every: time.Second, short: paceStep},
	} {
		pace.Clock = &steppedClock{Fake: NewFake(time.Unix(0, 0))}
		if full, err := pace.Next(ended); full != (name == "plain") || !errors.Is(err, context.Canceled) {
			t.Errorf("%s: Next on an ended context = %v, %v; want context.Canceled", name, full, err)
		}
	}
}
