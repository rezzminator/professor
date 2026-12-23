package testjail

import (
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// liftTimeLimits leaves no product bound a slow machine can reach: each (a dial, a probe, a lock
// wait) starts at testwait.HungLimit, a test whose subject is one lifting it through
// testwait.ExactBounds. The runner's own limit is its caller's `-timeout`: `go test` kills the binary
// a minute past it, so raising it in here would only cost a hung wait its name.
func liftTimeLimits() { clock.SetBoundFloor(testwait.HungLimit) }
