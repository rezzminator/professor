//go:build jail && linux

package main

import (
	"errors"
	"os"
	"os/exec"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Two programs, one the other's child, outlive the binary that started them, holding its output open and
// waiting for a writer that never comes: the wrapper ends them, or it would never end itself.
func init() {
	probes = append(probes, probe{
		name: "what it leaves running", run: func(f proofFixture) error {
			if err := unix.Mkfifo(f.foreign("fifo"), 0o600); err != nil {
				return err
			}
			command := exec.Command("/bin/sh", "-c", `(read x < "$1"; :) & read x < "$1"`, "sh", f.foreign("fifo"))
			command.Stdout, command.Stderr = os.Stdout, os.Stderr
			return command.Start()
		},
		rows: "exec\tsh -c (read x < \"$1\"; :) & read x < \"$1\" sh {foreign}/fifo\t1\nwrite\t{foreign}/fifo\t1\n",
	})
}

// startTraced starts the probe behind the filter with this test as its supervisor, which has answered nothing yet.
func startTraced(t *testing.T, f proofFixture, probe string) (*supervisor, *exec.Cmd) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	rules, err := newJudge(f.out, f.checkout+"/pfm/internal/x", self)
	if err != nil {
		t.Fatal(err)
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	mine, theirs := os.NewFile(uintptr(pair[0]), "supervisor"), os.NewFile(uintptr(pair[1]), "child")
	defer func() { _ = mine.Close() }()
	command := exec.Command(self, childVerb, self, "probe", probe, f.root)
	command.ExtraFiles = []*os.File{theirs}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if err := theirs.Close(); err != nil {
		t.Fatal(err)
	}
	listener, err := receiveListener(pair[0])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(listener) })
	s := &supervisor{judge: rules, listener: listener, root: uint32(command.Process.Pid), task: newTaskReader()}
	s.asking.alive = s.waiting
	return s, command
}

// Where a receive sleeps on past the last task, and where it ends by itself, the supervisor ends with that task.
func TestTheSupervisorEndsWithTheLastTask(t *testing.T) {
	var kernel unix.Utsname
	if err := unix.Uname(&kernel); err != nil {
		t.Fatal(err)
	}
	ways := []bool{false}
	if receiveEndsItself(unix.ByteSliceToString(kernel.Release[:])) {
		ways = append(ways, true)
	}
	for _, endsItself := range ways {
		s, command := startTraced(t, newProofFixture(t), "reads")
		if err := errors.Join(s.serve(endsItself), command.Wait(), s.err()); err != nil {
			t.Errorf("receive ends itself %v: %v", endsItself, err)
		}
		if row := s.reach[reachKey{"read", "/etc/hostname"}]; row == nil || row.count != 2 {
			t.Errorf("receive ends itself %v: /etc/hostname is %+v, want 2 reads", endsItself, row)
		}
	}
}

// A task killed while its call waits never ran it: no row, and no call the proof could not judge.
func TestATaskKilledInsideACall(t *testing.T) {
	s, command := startTraced(t, newProofFixture(t), "reads")
	for {
		s.current = notification{}
		switch errno := s.ioctl(unix.SECCOMP_IOCTL_NOTIF_RECV, unsafe.Pointer(&s.current)); errno {
		case 0:
		case unix.EINTR:
			continue
		case unix.ENOENT: // a signal took the task out of its call before the call was read; it asks again
			if over, err := s.poll(0); over || err != nil {
				t.Fatalf("the binary ended before it read /etc/hostname: over %v, %v", over, err)
			}
			continue
		default:
			t.Fatal(errno)
		}
		if err := s.request(&s.current, tracedCalls[s.current.nr]); err != nil {
			t.Fatal(err)
		}
		if len(s.asking.paths) > 0 && s.asking.paths[0].path == "/etc/hostname" {
			break
		}
		s.judgeCall(&s.current)
		s.reply = answer{id: s.current.id, flags: unix.SECCOMP_USER_NOTIF_FLAG_CONTINUE}
		if errno := s.ioctl(unix.SECCOMP_IOCTL_NOTIF_SEND, unsafe.Pointer(&s.reply)); errno != 0 {
			t.Fatal(errno)
		}
	}
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if got := childStatus(command.Wait()); got != 128+int(unix.SIGKILL) {
		t.Fatalf("the binary ended with %d", got)
	}
	reached := len(s.reach)
	s.judgeCall(&s.current)
	if err := s.err(); err != nil || len(s.reach) != reached || !s.started {
		t.Errorf(
			"after the kill: %v, %d new rows, started %v; want none, 0, true",
			err,
			len(s.reach)-reached,
			s.started,
		)
	}
}
