//go:build jail && linux

package gather

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// A process's start lands on the wall clock between the moment before its
// spawn, less the one 10 ms tick the kernel counts it in, and the moment
// Started returns: Started reads the boot clock, then the wall clock, so a
// pause between the two reads moves the answer later, never past its own
// wall-clock read. Killed and not yet reaped, the same child has one thread
// left and reads as a zombie. The directory of processes, read from its pid on, names it.
func TestLinuxProcFSStartedPlacesTheSpawnOnTheWallClock(t *testing.T) {
	before := time.Now()
	hold := testwait.HoldArgv()
	command := exec.Command(hold[0], hold[1:]...)
	command.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} // a killed runner runs no cleanup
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
	var entries pidEntries
	pid := command.Process.Pid
	if named, known, err := entries.between(pid, pid); err != nil || !known || !slices.Equal(named, []int{pid}) {
		t.Fatalf("the processes from %d to %[1]d = %v, known %t, %v; want it alone", pid, named, known, err)
	}
	if newest, err := newestPID(""); err != nil || newest <= 0 {
		t.Fatalf("newestPID = %d, %v; want a pid", newest, err)
	}
	if err := command.Process.Kill(); err != nil {
		t.Fatalf("kill tail: %v", err)
	}
	testwait.Until(t, "the killed child to read as a zombie", func() (bool, string) {
		identity, err := identities.ProcessIdentity(command.Process.Pid)
		return err == nil && identity.Zombie, fmt.Sprintf("%+v, %v", identity, err)
	})
}

// The kernel's own answer for a folder removed under a process, and for one that lives under the name the kernel
// gives a removed one.
func TestLinuxWorkingDirectoryOfARemovedFolder(t *testing.T) {
	for _, test := range []struct {
		name   string
		remove bool
	}{{"gone", true}, {"kept", false}, {"named (deleted)", false}} {
		folder := filepath.Join(t.TempDir(), test.name)
		if err := os.Mkdir(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		hold := testwait.HoldArgv()
		command := exec.Command(hold[0], hold[1:]...)
		command.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} // a killed runner runs no cleanup
		command.Dir = folder
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = command.Process.Kill()
			_ = command.Wait()
		})
		if test.remove {
			if err := os.Remove(folder); err != nil {
				t.Fatal(err)
			}
		}
		got, err := NewProcFS("").(ProcWorkingDirectory).WorkingDirectory(command.Process.Pid)
		if want := (WorkingDirectory{Path: folder, Deleted: test.remove}); err != nil || got != want {
			t.Errorf("%s: WorkingDirectory = %+v, %v; want %+v", test.name, got, err, want)
		}
	}
}
