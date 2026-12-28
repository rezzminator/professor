//go:build jail && linux

package chatmemory

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// Three real processes an ended chat left, told by the kernel's own words for their start and folder: the one whose
// folder is really removed ends first, the one in a temporary folder a day later, the one elsewhere never.
func TestRealLeftoversEndByRealSignals(t *testing.T) {
	removed, temporary := filepath.Join(t.TempDir(), "removed"), t.TempDir()
	if err := os.Mkdir(removed, 0o755); err != nil {
		t.Fatal(err)
	}
	host := leftHost(t, 1)
	native := gather.NewProcFS("")
	host.keeper.Door = gather.NewDoor(native)
	type child struct {
		identity gather.Identity
		exit     chan syscall.Signal
	}
	start := func(folder string) child {
		hold := testwait.HoldArgv()
		command := exec.Command(hold[0], hold[1:]...)
		command.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} // a killed runner runs no cleanup
		command.Dir = folder
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		exit := make(chan syscall.Signal, 1)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = command.Wait() // the state says how it ended
			exit <- command.ProcessState.Sys().(syscall.WaitStatus).Signal()
		}()
		t.Cleanup(func() {
			_ = command.Process.Kill()
			<-done
		})
		identity, err := gather.IdentifyProcess(native, command.Process.Pid)
		if err != nil {
			t.Fatal(err)
		}
		return child{identity, exit}
	}
	first, second, survivor := start(removed), start(temporary), start(paths.SystemProcRoot())
	if err := os.Remove(removed); err != nil {
		t.Fatal(err)
	}
	for _, one := range []child{first, second, survivor} {
		folder, err := os.Readlink(filepath.Join(paths.SystemProcRoot(), strconv.Itoa(one.identity.PID), "cwd"))
		if err != nil {
			t.Fatal(err)
		}
		host.leave(running{pid: one.identity.PID, start: int(one.identity.Start), argv: "tail", cwd: folder})
	}
	living := func(when string, all ...child) {
		t.Helper()
		for _, one := range all {
			if alive, err := host.keeper.Door.Alive(one.identity); err != nil || !alive {
				t.Fatalf("%s pid %d lives = %t, %v; log: %s", when, one.identity.PID, alive, err, host.log.String())
			}
		}
	}
	ended := func(what string, one child) {
		t.Helper()
		if signal, _ := testwait.Receive(t, what, one.exit); signal != syscall.SIGTERM {
			t.Fatalf("%s: by %v, want %v", what, signal, syscall.SIGTERM)
		}
		host.end(one.identity.PID)
	}
	host.after(0)
	host.after(10*time.Minute - time.Second)
	living("before its time", first, second, survivor)
	host.after(time.Second)
	ended("the end of the one in the removed folder", first)
	living("after the first ended", second, survivor)
	host.after(24 * time.Hour)
	ended("the end of the one in the temporary folder", second)
	living("after the second ended", survivor)
}
