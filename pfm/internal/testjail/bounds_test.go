package testjail

import (
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

// Every test binary's Run lifted the product bounds before any test.
func TestRunLiftsProductBounds(t *testing.T) {
	if got := clock.Bound(time.Millisecond); got != 30*time.Minute {
		t.Fatalf("Bound(1ms) in a test binary = %s, want 30m0s", got)
	}
}
