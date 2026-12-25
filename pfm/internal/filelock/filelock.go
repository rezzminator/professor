// Package filelock is a file lock: taken without waiting for the
// one-worker-per-chat lock of the paced status line, its source daemon's
// single-instance and start locks and the Herdr seat naming; waited for where
// two renders write one session's pulse readings.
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

// Take takes path's flock without waiting; held=false with a nil error
// means another process holds it. Closing the file releases it. label names
// the lock in every error.
func Take(label, path string) (*os.File, bool, error) {
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("open %s %s: %w", label, path, err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		closeErr := lock.Close()
		if closeErr != nil {
			closeErr = fmt.Errorf("close %s %s: %w", label, path, closeErr)
		}
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, closeErr
		}
		return nil, false, errors.Join(fmt.Errorf("lock %s %s: %w", label, path, err), closeErr)
	}
	return lock, true, nil
}

// waitPoll is how long Wait leaves a held lock before it asks again.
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
