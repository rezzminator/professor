package mockengine

import (
	"context"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// TestMockClockNextStepsToTheEarliestArmedWait: next moves to the earliest wait armed on the mock's clock,
// fires it alone, and waits for one to be armed when none is; a bound (a hook's timeout) armed with it is never
// stepped to or past, only Advance ends it; a closed reader ends it unmoved.
func TestMockClockNextStepsToTheEarliestArmedWait(t *testing.T) {
	clk := newMockClock()
	start := clk.Now()
	late, early := clk.NewTimer(time.Second), clk.NewTimer(300*time.Millisecond)
	if due, ok := clk.next(nil); !ok || due != 300*time.Millisecond {
		t.Fatalf("next = %s, %t, want 300ms to the earlier timer", due, ok)
	}
	if _, ok := testwait.Receive(t, "the earlier timer to fire", early.C()); !ok {
		t.Fatal("the earlier timer's channel closed")
	}
	if got := clk.Pending(); got != 1 {
		t.Fatalf("pending after next = %d, want the later timer alone", got)
	}
	late.Stop()
	stepped := make(chan time.Duration, 1)
	go func() {
		due, _ := clk.next(nil)
		stepped <- due
	}()
	clk.NewTimer(2 * time.Second)
	if due, _ := testwait.Receive(t, "next to step to the timer armed after it began", stepped); due != 2*time.Second {
		t.Fatalf("next = %s, want 2s to the timer armed while it waited", due)
	}
	done := make(chan struct{})
	close(done)
	if due, ok := clk.next(done); ok || due != 0 {
		t.Fatalf("next with its reader closed = %s, %t, want 0s, false", due, ok)
	}
	hook, cancel := clockBound(context.Background(), clk, 5*time.Second)
	defer cancel()
	go func() {
		due, _ := clk.next(nil)
		stepped <- due
	}()
	tick := clk.NewTicker(3 * time.Second)
	due, _ := testwait.Receive(t, "next to step to the tick armed after the bound", stepped)
	if second, _ := clk.next(nil); due != 3*time.Second || second != 3*time.Second { // 6s, past the 5s bound
		t.Fatalf("next stepped %s, then %s, want 3s each to the tick, never to the bound", due, second)
	}
	tick.Stop()
	// Read off the bound clock itself: a bound next had reached would end its context only later, in a goroutine.
	if got, moved := clk.bounds.Pending(), clk.bounds.Now().Sub(start); got != 1 || moved != 0 {
		t.Fatalf("after next alone the bound clock moved %s with %d bounds pending, want 0s and 1", moved, got)
	}
	if err := hook.Err(); err != nil {
		t.Fatalf("the 5s bound ended %v (cause %v) on next alone, want it alive", err, context.Cause(hook))
	}
	clk.Advance(5 * time.Second)
	testwait.Until(t, "the bound to end once the test advances past it", func() (bool, string) {
		return boundPassed(hook), "alive"
	})
	if moved := clk.Now().Sub(start); moved != 13300*time.Millisecond {
		t.Fatalf("the clock moved %s in all, want 13.3s", moved)
	}
}

// TestClockBoundEndsOnlyOnceTheBoundPasses: a clockBound context ends at its bound on its clock and names
// that cause; one its caller or parent ends first stops its timer and never reads as the bound passing.
func TestClockBoundEndsOnlyOnceTheBoundPasses(t *testing.T) {
	for _, row := range []struct {
		name        string
		end         func(clk *mockClock, cancel, cancelParent func())
		boundPassed bool
	}{
		{"the bound passes", func(clk *mockClock, _, _ func()) { clk.Advance(5 * time.Second) }, true},
		{"its caller cancels", func(_ *mockClock, cancel, _ func()) { cancel() }, false},
		{"its parent ends", func(_ *mockClock, _, cancelParent func()) { cancelParent() }, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			clk := newMockClock()
			armed := 0
			clk.onArm = func() { armed++ }
			parent, cancelParent := context.WithCancel(context.Background())
			defer cancelParent()
			bounded, cancel := clockBound(parent, clk, 5*time.Second)
			defer cancel()
			if armed != 1 {
				t.Fatalf("a bound armed alone told the control reader %d times, want once", armed)
			}
			clk.Advance(5*time.Second - time.Nanosecond)
			if err := bounded.Err(); err != nil {
				t.Fatalf("ended %v a nanosecond before its bound, want it alive", err)
			}
			row.end(clk, cancel, cancelParent)
			testwait.Until(t, "the bounded context to end", func() (bool, string) {
				return bounded.Err() != nil, "alive"
			})
			if got := boundPassed(bounded); got != row.boundPassed {
				t.Fatalf("boundPassed = %t (cause %v), want %t", got, context.Cause(bounded), row.boundPassed)
			}
			cancel()
			if got := clk.bounds.Pending(); got != 0 {
				t.Fatalf("%d bounds still armed once the context is cancelled, want none", got)
			}
		})
	}
}

// TestMockClockArmsNothingInTheMiddleOfAnAdvance: a bound armed by a goroutine the advance's timed acts woke waits
// for the whole advance, so it counts from the new time and does not pass at once.
func TestMockClockArmsNothingInTheMiddleOfAnAdvance(t *testing.T) {
	clk := newMockClock()
	armed := make(chan clock.Timer, 1)
	clk.between = func() {
		go func() { armed <- clk.newBound(time.Second) }()
		testwait.Until(t, "the bound to be armed or to wait for the advance", func() (bool, string) {
			if len(armed) == 1 {
				return true, ""
			}
			return testwait.Blocked("mockengine.(*mockClock).newBound")
		})
	}
	clk.Advance(2 * time.Second)
	bound, _ := testwait.Receive(t, "the bound to be armed", armed)
	select {
	case <-bound.C():
		t.Fatal("a 1s bound armed during a 2s advance passed at once, want it due 1s after the advance")
	default:
	}
}
