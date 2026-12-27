//go:build jail && linux

package gather

import (
	"fmt"
	"os/exec"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// A process's start lands on the wall clock between the moment before its
// spawn, less the one 10 ms tick the kernel counts it in, and the moment
// Started returns: Started reads the boot clock, then the wall clock, so a
// pause between the two reads moves the answer later, never past its own
// wall-clock read. Killed and not yet reaped, the same child has one thread
// left and reads as a zombie.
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
	identities := NewProcFS("").(ProcIdentity)
	if identity, err := identities.ProcessIdentity(command.Process.Pid); err != nil || identity.Zombie {
		t.Fatalf("ProcessIdentity of the running child = %+v, %v; want it alive", identity, err)
	}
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
	if err := command.Process.Kill(); err != nil {
		t.Fatalf("kill tail: %v", err)
	}
	testwait.Until(t, "the killed child to read as a zombie", func() (bool, string) {
		identity, err := identities.ProcessIdentity(command.Process.Pid)
		return err == nil && identity.Zombie, fmt.Sprintf("%+v, %v", identity, err)
	})
}
