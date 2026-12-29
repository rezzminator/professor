package schedule

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/rezzminator/professor/pfm/internal/filelock"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// ComposerWait bounds a revived chat's composer wait; the installer gate bounds its wait by it.
const ComposerWait = 90 * time.Second

// FireLockPath is the schedule lock, beside the shared state database.
func FireLockPath(values paths.Values) string {
	return filepath.Join(filepath.Dir(values.StateDB), "schedule-fire.lock")
}

// TakeFireLock takes the schedule lock without waiting; held is false when another pfm has it. unlock
// releases it, and the file is kept so a concurrent opener never races an unlink.
func TakeFireLock(values paths.Values) (unlock func() error, held bool, err error) {
	path := FireLockPath(values)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false, errors.Join(fmt.Errorf("create schedule lock directory for %s", path), err)
	}
	file, held, err := filelock.Take("schedule lock", path)
	if err != nil || !held {
		return nil, false, err
	}
	return file.Close, true, nil
}
