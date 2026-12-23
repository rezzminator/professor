package testwait

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

// ExactBounds runs the rest of t with every product bound (clock.Bound) as written, for a test whose
// subject is one of them: its fixture must be able to reach that bound and nothing healthy in it may.
// Connecting to a socket (clock.DialBound) stays raised: it is no test's subject.
// The test must not run in parallel.
func ExactBounds(t testing.TB) {
	t.Helper()
	previous := clock.SetBoundFloor(0)
	t.Cleanup(func() { clock.SetBoundFloor(previous) })
}

// ExactBusyTimeout is ExactBounds for the database busy timeout alone: for a test that holds the lock
// itself and drives real processes or sockets whose own bounds must stay raised. Not in parallel either.
func ExactBusyTimeout(t testing.TB) {
	t.Helper()
	previous := clock.SetBusyFloor(0)
	t.Cleanup(func() { clock.SetBusyFloor(previous) })
}
