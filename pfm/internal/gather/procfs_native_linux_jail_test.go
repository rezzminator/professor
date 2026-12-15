//go:build jail && linux

package gather

import (
	"os/exec"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// A process's start lands on the wall clock between the moment before its
// spawn, less the one 10 ms tick the kernel counts it in, and the moment
// Started returns: Started reads the boot clock, then the wall clock, so a
// pause between the two reads moves the answer later, never past its own
// wall-clock read.
func TestLinuxProcFSStartedPlacesTheSpawnOnTheWallClock(t *testing.T) {
	before := time.Now()
	hold := testwait.HoldArgv()
	command := exec.Command(hold[0], hold[1:]...)
	if err := command.Start(); err != nil {
		t.Fatalf("start tail: %v", err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_ = command.Wait()
	})
	started, err := NewProcFS("").(ProcStart).Started(command.Process.Pid)
	after := time.Now()
	if err != nil {
		t.Fatalf("Started(%d): %v", command.Process.Pid, err)
	}
	if started.Before(before.Add(-time.Second/userHZ)) || started.After(after) {
		t.Fatalf("Started(%d) = %s, want between %s (one tick early) and %s",
			command.Process.Pid, started.Format(time.RFC3339Nano), before.Format(time.RFC3339Nano),
			after.Format(time.RFC3339Nano))
	}
}
