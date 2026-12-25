// Package filelock is a file lock taken without waiting: the one-worker-per-chat
// lock of the paced status line and the single-instance and start locks of its
// source daemon.
package filelock

import (
	"errors"
	"fmt"
	"os"
	"syscall"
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
