package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"

	"golang.org/x/sys/unix"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// live counts the traced processes of this wrapper still running: what outlives them is ended once the last
// is gone (endOutlivers), as only then is every remaining child of the wrapper such a leftover.
var live struct {
	sync.Mutex
	count int
}

// process runs argv behind the filter and judges it to its end, its rows written under the part's own file.
func (w *wrapped) process(part string, argv []string, stdout, stderr *os.File) (int, error) {
	rules, err := newJudge(w.out, w.pkgdir, argv[0])
	if err != nil {
		return exitBlind, err
	}
	status, err := w.supervise(rules, argv, stdout, stderr)
	slug := w.slug
	if part != "" {
		slug += "#" + part
	}
	return status, errors.Join(err, rules.write(slug), rules.err())
}

func (w *wrapped) supervise(rules *judge, argv []string, stdout, stderr *os.File) (int, error) {
	self, err := os.Executable()
	if err != nil {
		return exitBlind, fmt.Errorf("name this program: %w", err)
	}
	var kernel unix.Utsname
	if err := unix.Uname(&kernel); err != nil {
		return exitBlind, fmt.Errorf("read the kernel's release: %w", err)
	}
	// what the binary leaves behind becomes this process's child, never init's
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		return exitBlind, fmt.Errorf("adopt the binary's descendants: %w", err)
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return exitBlind, fmt.Errorf("open the listener's socket: %w", err)
	}
	mine, theirs := os.NewFile(uintptr(pair[0]), "supervisor"), os.NewFile(uintptr(pair[1]), childVerb)
	defer func() { _ = mine.Close() }() // its one message is read by then
	live.Lock()
	process, err := deps.RealRunner{}.Start(context.Background(), append([]string{self, childVerb}, argv...),
		deps.StartOptions{Env: w.env, Stdin: os.Stdin, Stdout: stdout, Stderr: stderr, ExtraFiles: []*os.File{theirs}})
	if err == nil {
		live.count++
	}
	live.Unlock()
	closed := theirs.Close()
	if err != nil {
		return exitBlind, fmt.Errorf("start %s: %w", argv[0], errors.Join(err, closed))
	}
	served := make(chan error, 1)
	go func() {
		listener, err := receiveListener(pair[0])
		if err == nil {
			s := &supervisor{judge: rules, listener: listener, root: uint32(process.Pid()), task: newTaskReader()}
			err = errors.Join(
				s.serve(receiveEndsItself(unix.ByteSliceToString(kernel.Release[:]))),
				unix.Close(listener),
			)
		}
		served <- err
	}()
	status := childStatus(process.Wait())
	live.Lock()
	live.count--
	if live.count == 0 {
		err = endOutlivers()
	}
	live.Unlock()
	return status, errors.Join(err, closed, <-served)
}

func receiveListener(socket int) (int, error) {
	body, control := make([]byte, 1), make([]byte, unix.CmsgSpace(4))
	_, size, _, _, err := unix.Recvmsg(socket, body, control, unix.MSG_CMSG_CLOEXEC)
	if err != nil {
		return -1, fmt.Errorf("receive the filter's listener: %w", err)
	}
	messages, err := unix.ParseSocketControlMessage(control[:size])
	if err != nil || len(messages) == 0 {
		return -1, fmt.Errorf("the binary's process ended before its filter stood: %w", errors.Join(err, unix.ENODATA))
	}
	fds, err := unix.ParseUnixRights(&messages[0])
	if err != nil || len(fds) != 1 {
		return -1, fmt.Errorf("the listener message holds %d descriptors: %w", len(fds), errors.Join(err, unix.EBADMSG))
	}
	return fds[0], nil
}

// endOutlivers ends every program the binaries started and left running: each already has its exec row, its
// calls are no longer judged, and one that never ends would hold the proof up. Every child of this process is
// one, as every traced process has been waited for; ending a child makes its own children this process's.
func endOutlivers() error {
	reader := newTaskReader()
	for {
		// no child at all needs no walk of the process table
		if _, err := unix.Wait4(-1, nil, unix.WNOHANG, nil); errors.Is(err, unix.ECHILD) {
			return nil
		}
		entries, err := os.ReadDir(reader.proc)
		if err != nil {
			return fmt.Errorf("list what the binary left running: %w", err)
		}
		children := 0
		for _, entry := range entries {
			pid, err := strconv.Atoi(entry.Name())
			if err != nil {
				continue // no process
			}
			if _, parent, err := reader.image(uint32(pid)); err != nil || parent != os.Getpid() {
				continue // gone meanwhile, or not left behind
			}
			children++
			if err := unix.Kill(pid, unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
				return fmt.Errorf("end process %d the binary left running: %w", pid, err)
			}
		}
		options := 0
		if children == 0 {
			options = unix.WNOHANG // one may have become this process's since it looked, and nobody ended it
		}
		_, err = unix.Wait4(-1, nil, options, nil)
		if errors.Is(err, unix.ECHILD) {
			return nil
		}
		if err != nil && !errors.Is(err, unix.EINTR) {
			return fmt.Errorf("end the %d processes the binary left running: %w", children, err)
		}
	}
}
