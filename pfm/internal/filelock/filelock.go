// Package filelock is pfm's one door to flock: Try, Lock, ShareLock and Unlock
// on an open file, LockPolling and LockWithin for a bounded wait on one, and Take and Wait
// for a lock file named by path.
package filelock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

// ErrHeld is the error of a lock another open file holds.
var ErrHeld error = syscall.EWOULDBLOCK

// Try takes file's exclusive lock without waiting; a held one answers ErrHeld.
// The errors of this file's calls are the bare syscall ones, for the caller to
// name.
func Try(file *os.File) error { return flock(file, syscall.LOCK_EX|syscall.LOCK_NB) }

// Lock takes file's exclusive lock, waiting for its holder however long it is.
func Lock(file *os.File) error { return flock(file, syscall.LOCK_EX) }

// ShareLock takes file's shared lock, waiting for an exclusive holder.
func ShareLock(file *os.File) error { return flock(file, syscall.LOCK_SH) }

// Unlock releases file's lock for every copy of its descriptor, one a forked
// child holds until it execs included; closing the file alone does not.
func Unlock(file *os.File) error { return flock(file, syscall.LOCK_UN) }

func flock(file *os.File, how int) error {
	for {
		if err := syscall.Flock(int(file.Fd()), how); !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

// LockPolling asks for file's exclusive lock every pause until it has it or ctx ends.
// lockErr is a lock that could not be asked for, waitErr the wait's end.
func LockPolling(ctx context.Context, clk clock.Clock, file *os.File, pause time.Duration) (lockErr, waitErr error) {
	for {
		if err := Try(file); !errors.Is(err, ErrHeld) {
			return err, nil
		}
		if err := clk.Sleep(ctx, pause); err != nil {
			return nil, err
		}
	}
}

// LockWithin asks for file's exclusive lock every pause for up to limit; a lock
// still held then answers ErrHeld.
func LockWithin(clk clock.Clock, file *os.File, limit, pause time.Duration) error {
	deadline := clk.Now().Add(limit)
	for {
		err := Try(file)
		if !errors.Is(err, ErrHeld) || !clk.Now().Before(deadline) {
			return err
		}
		if err := clk.Sleep(context.Background(), pause); err != nil {
			return err
		}
	}
}

// awaitLimit is how long Await gives a holder before it calls it hung.
const awaitLimit = 30 * time.Second

// Await is LockWithin for a wait nothing else bounds: a holder that hangs costs its
// waiter awaitLimit, and the error says so.
func Await(file *os.File) error {
	err := LockWithin(clock.Real, file, clock.Bound(awaitLimit), waitPoll)
	if errors.Is(err, ErrHeld) {
		return fmt.Errorf("still held after %s: %w", awaitLimit, err)
	}
	return err
}

// Take takes path's flock without waiting; held=false with a nil error
// means another process holds it. Closing the file releases it. label names
// the lock in every error.
func Take(label, path string) (*os.File, bool, error) {
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("open %s %s: %w", label, path, err)
	}
	if err := Try(lock); err != nil {
		closeErr := lock.Close()
		if closeErr != nil {
			closeErr = fmt.Errorf("close %s %s: %w", label, path, closeErr)
		}
		if errors.Is(err, ErrHeld) {
			return nil, false, closeErr
		}
		return nil, false, errors.Join(fmt.Errorf("lock %s %s: %w", label, path, err), closeErr)
	}
	return lock, true, nil
}

// waitPoll is how long a waiter leaves a held lock before it asks again.
const waitPoll = 5 * time.Millisecond

// Wait takes path's flock, waiting up to limit for its holder, so a holder that
// hangs costs its waiter limit and no more. Closing the file releases it. label
// names the lock in every error.
func Wait(label, path string, clk clock.Clock, limit time.Duration) (*os.File, error) {
	deadline := clk.Now().Add(limit)
	for {
		lock, held, err := Take(label, path)
		if err != nil {
			return nil, err
		}
		if held {
			named, err := stillNamed(lock, path)
			if named {
				return lock, nil
			}
			// The path was removed or made anew under this lock: take that one.
			if err = errors.Join(err, lock.Close()); err != nil {
				return nil, fmt.Errorf("check %s %s: %w", label, path, err)
			}
		}
		if !clk.Now().Before(deadline) {
			return nil, fmt.Errorf("lock %s %s: still held after %s", label, path, limit)
		}
		if err := clk.Sleep(context.Background(), waitPoll); err != nil {
			return nil, fmt.Errorf("wait for %s %s: %w", label, path, err)
		}
	}
}

// stillNamed reports whether path still names the open lock.
func stillNamed(lock *os.File, path string) (bool, error) {
	opened, err := lock.Stat()
	if err != nil {
		return false, err
	}
	named, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(opened, named), nil
}
