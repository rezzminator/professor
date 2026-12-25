package clock

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestFloor is the floor a test build of pfm starts its bounds at: the `go test -timeout` the fence's
// suites run under, so no inner limit ends a slow step there before the runner itself would.
const TestFloor = 30 * time.Minute

// boundFloor is the least a Bound may be; zero, the shipped binary's value, leaves every bound as written.
var boundFloor atomic.Int64

// boundFloorText is the floor a test build of pfm starts its bounds at, empty in a released one. The e2e
// suite sets it at link time (-ldflags "-X .../clock.boundFloorText=30m0s", testjail.BoundFloorLinkFlag),
// so the build recompiles nothing; the journey's build sets it by tag (bound_floor.go).
var boundFloorText string

// exactSocket is the server BoundTo never raises a bound for: the one a suite stopped, empty in a
// released pfm and wherever paths.EnvTestBoundExact is unset. Set by init alone.
var exactSocket string

// A test build's every Bound starts at boundFloorText. A server the step stopped answers nobody, so the
// bound on a call to it has to expire: paths.EnvTestBoundExact names it. A released pfm reads neither.
func init() {
	if boundFloorText == "" {
		return
	}
	floor, err := time.ParseDuration(boundFloorText)
	if err != nil {
		panic(fmt.Sprintf("boundFloorText=%q: %v", boundFloorText, err))
	}
	SetBoundFloor(floor)
	exactSocket = (paths.OSEnv{}).Get(paths.EnvTestBoundExact)
}

// Bound is how long production code gives something outside it (a process, a socket, a lock, a server)
// before giving up, wherever the host's own clock or kernel counts it: d, or longer where a test binary
// raised the floor, so no test fails because a slow machine outran a product bound. A d that is not
// positive, "no bound" or "already past", is returned as it is.
func Bound(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	return max(d, time.Duration(boundFloor.Load()))
}

// BoundTo is Bound for a call to the tmux server at socketPath: d itself for the server a suite stopped
// (exactSocket), whose silence is the subject, so its bound expires when a released pfm's does.
func BoundTo(socketPath string, d time.Duration) time.Duration {
	if exactSocket != "" && socketPath == exactSocket {
		return d
	}
	return Bound(d)
}

// busyFloor is the same floor for BusyBound, apart so a test holding a database lock can have the
// product's busy timeout expire while every other bound stays raised.
var busyFloor atomic.Int64

// BusyBound is Bound for a database's busy timeout, the wait for another writer's lock.
func BusyBound(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	return max(d, time.Duration(busyFloor.Load()))
}

// dialFloor is the floor of DialBound. Lifting the other bounds leaves it: connecting to a socket
// that is listening is never a test's subject, only the exchange that follows is.
var dialFloor atomic.Int64

// DialBound is Bound for connecting to a local socket.
func DialBound(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	return max(d, time.Duration(dialFloor.Load()))
}

// SetBoundFloor sets the floor of Bound and BusyBound, and raises DialBound's with a floor above
// zero, and returns the one Bound had. Its callers are
// test support alone: internal/testjail raises it in every test binary, testwait.ExactBounds lifts it
// for one test.
func SetBoundFloor(floor time.Duration) time.Duration {
	if floor > 0 {
		dialFloor.Store(int64(floor))
	}
	busyFloor.Store(int64(floor))
	return time.Duration(boundFloor.Swap(int64(floor)))
}

// SetBusyFloor sets BusyBound's floor alone and returns the one it replaced, for testwait.ExactBusyTimeout.
func SetBusyFloor(floor time.Duration) time.Duration {
	return time.Duration(busyFloor.Swap(int64(floor)))
}
