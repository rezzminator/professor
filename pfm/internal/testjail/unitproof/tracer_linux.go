package main

import (
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

const (
	tracesCalls = true
	platform    = "linux"
)

var processRoot = paths.SystemProcRoot()

// notification is struct seccomp_notif: one call stopped before the kernel runs it.
type notification struct {
	id         uint64
	pid, flags uint32 // pid is the calling thread's
	nr         int32
	arch       uint32
	ip         uint64
	args       [6]uint64
}

// answer is struct seccomp_notif_resp.
type answer struct {
	id    uint64
	value int64
	errno int32
	flags uint32
}

// supervisor answers the calls of one traced process and of all it leaves behind, each judged first.
type supervisor struct {
	*judge
	listener int
	root     uint32 // the traced process
	task     *taskReader
	asking   request
	current  notification
	reply    answer
	own      image // the test binary's program image, read when a second exec comes
	helper   image // execFiltered's, before the first
	foreign  bool  // a program was started: a task may no longer be the binary's
}

// uninterrupted makes call until no signal cut it short, the Go runtime's own preemption too: a call cut short
// says nothing of the task it asks about.
func uninterrupted(call func() unix.Errno) unix.Errno {
	for {
		if errno := call(); errno != unix.EINTR {
			return errno
		}
	}
}

// heard reads a poll of the listener: a call waits, or the last task behind the filter is gone. Neither is a
// poll a signal cut short, which the kernel answers with POLLERR.
func heard(events int16) (call, over bool) {
	call = events&unix.POLLIN != 0
	return call, !call && events&unix.POLLHUP != 0
}

func (s *supervisor) ioctl(request uintptr, argument unsafe.Pointer) unix.Errno {
	_, _, errno := unix.RawSyscall(unix.SYS_IOCTL, uintptr(s.listener), request, uintptr(argument))
	return errno
}

// serve answers calls until no task is behind the filter any more: the listener then hangs up. endsItself is
// receiveEndsItself of this kernel.
func (s *supervisor) serve(endsItself bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s.asking.alive = s.waiting
	// The kernel then switches straight between a call and its answer on one CPU; one without the flag
	// (before 6.6) only answers more slowly.
	errno := uninterrupted(func() unix.Errno {
		_, _, errno := unix.RawSyscall(unix.SYS_IOCTL, uintptr(s.listener), unix.SECCOMP_IOCTL_NOTIF_SET_FLAGS,
			unix.SECCOMP_USER_NOTIF_FD_SYNC_WAKE_UP)
		return errno
	})
	if errno != 0 && errno != unix.EINVAL && errno != unix.ENOTTY {
		return fmt.Errorf("set the listener's flags: %w", errno)
	}
	for {
		if !endsItself {
			if over, err := s.poll(-1); over || err != nil {
				return err
			}
		}
		s.current = notification{}
		switch _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(s.listener), unix.SECCOMP_IOCTL_NOTIF_RECV,
			uintptr(unsafe.Pointer(&s.current))); errno {
		case 0:
		case unix.EINTR:
			continue
		case unix.ENOENT: // the task was killed before its call was read, or it was the last one
			if over, err := s.poll(0); over || err != nil {
				return err
			}
			continue
		default:
			return fmt.Errorf("the listener is lost: %w", errno)
		}
		s.judgeCall(&s.current)
		s.reply = answer{id: s.current.id, flags: unix.SECCOMP_USER_NOTIF_FLAG_CONTINUE}
		errno := uninterrupted(
			func() unix.Errno { return s.ioctl(unix.SECCOMP_IOCTL_NOTIF_SEND, unsafe.Pointer(&s.reply)) },
		)
		if errno != 0 && errno != unix.ENOENT {
			return fmt.Errorf("the listener takes no answer: %w", errno)
		}
	}
}

// receiveEndsItself reports a kernel (6.11 on) whose receive returns once the last task is gone. An older one
// sleeps on for ever, so there each receive waits for a call to be announced first, a kernel entry more a call.
func receiveEndsItself(release string) bool {
	var major, minor int
	if _, err := fmt.Sscanf(release, "%d.%d", &major, &minor); err != nil {
		return false
	}
	return major > 6 || (major == 6 && minor >= 11)
}

// poll waits up to timeout milliseconds, -1 for ever, for a call or the end of the last task, and reports the
// latter.
func (s *supervisor) poll(timeout int) (over bool, err error) {
	listener := []unix.PollFd{{Fd: int32(s.listener), Events: unix.POLLIN}}
	for {
		if _, err := unix.Poll(listener, timeout); err != nil && !errors.Is(err, unix.EINTR) {
			return false, fmt.Errorf("wait for a call: %w", err)
		}
		if call, over := heard(listener[0].Revents); call || over || (timeout == 0 && listener[0].Revents == 0) {
			return over, nil
		}
		listener[0].Revents = 0
	}
}

// waiting reports whether the current call still waits for its answer: only the kernel's word that it does not
// drops one.
func (s *supervisor) waiting() bool {
	return uninterrupted(func() unix.Errno {
		return s.ioctl(unix.SECCOMP_IOCTL_NOTIF_ID_VALID, unsafe.Pointer(&s.current.id))
	}) != unix.ENOENT
}

func (s *supervisor) judgeCall(n *notification) {
	if s.foreign && s.isForeign(n.pid) {
		return // a started program is its exec row alone
	}
	call, known := tracedCalls[n.nr]
	if n.arch != nativeArch || !known {
		s.fail("syscall %d of architecture %#x, which the proof does not know", n.nr, n.arch)
		return
	}
	if err := s.request(n, call); err != nil {
		if s.waiting() {
			s.fail("%s: %v", call.name, err)
		}
		return
	}
	switch call.slots[0].mode {
	case starts:
		s.start()
	case connects:
		s.socket(&s.asking)
	default:
		s.call(&s.asking)
	}
}

// start judges an exec, and from the first that is not the binary's own on tells the binary's tasks from
// the started programs by their image.
func (s *supervisor) start() {
	if len(s.asking.paths) == 0 {
		return // an exec of no path starts nothing
	}
	if !s.foreign {
		found, _, err := s.task.image(s.root)
		if err != nil || found.hidden() {
			s.fail("%s: the test binary's image cannot be read: %v", s.asking.name, err)
			return
		}
		if s.started && found == s.helper && s.asking.paths[0].path == s.binary {
			return // the first exec again: a signal restarted it
		}
		s.own = found
	}
	if s.exec(&s.asking) {
		s.helper = s.own
		return
	}
	s.foreign = true
}

// isForeign reports whether tid runs a program the binary started. It is asked of the task as it is now, so a
// thread id the kernel gives out again never carries an ended program's answer. A task that hides its image
// counts as the binary's: its calls are judged, or reported as unreadable.
func (s *supervisor) isForeign(tid uint32) bool {
	found, _, err := s.task.image(tid)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.ESRCH) {
		return true // gone, its call with it
	}
	if err != nil {
		s.fail("tell a task's program: %v", err)
		return true
	}
	return !found.hidden() && found != s.own
}
