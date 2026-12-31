package statusline

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/cachedline"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/filelock"
)

// pruneStaleFiles removes, at most once per cachedline.PruneEvery, every file in dir not
// written for maxAge, then the oldest of the rest until they fit in maxBytes. A
// held lock and the files of a running worker stay, however old.
// A failure is told on warn and leaves the file for the next prune.
func pruneStaleFiles(dir string, now time.Time, maxAge time.Duration, maxBytes int64, warn io.Writer) {
	if !claimPrune(dir, now, warn) {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		fmt.Fprintf(warn, "statusline: list %s for pruning: %v\n", dir, err)
		return
	}
	type held struct {
		path     string
		size     int64
		modified time.Time
	}
	var kept []held
	total := int64(0)
	remove := func(path string) bool {
		if running, err := workerRuns(path); err != nil {
			fmt.Fprintf(warn, "statusline: prune %s (kept): %v\n", path, err)
			return false
		} else if running {
			return false
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(warn, "statusline: prune %s: %v\n", path, err)
			return false
		}
		return true
	}
	for _, entry := range entries {
		if entry.Name() == cachedline.PruneStamp {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				fmt.Fprintf(warn, "statusline: stat %s for pruning: %v\n", path, err)
			}
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if now.Sub(info.ModTime()) > maxAge {
			remove(path)
			continue
		}
		kept = append(kept, held{path: path, size: info.Size(), modified: info.ModTime()})
		total += info.Size()
	}
	sort.Slice(kept, func(a, b int) bool { return kept[a].modified.Before(kept[b].modified) })
	for index := 0; total > maxBytes && index < len(kept); index++ {
		if remove(kept[index].path) {
			total -= kept[index].size
		}
	}
}

// claimPrune reports whether dir's prune is due, stamping it done at now.
func claimPrune(dir string, now time.Time, warn io.Writer) bool {
	due, err := cachedline.PruneDue(dir, now)
	if err != nil {
		fmt.Fprintf(warn, "statusline: %v\n", err)
	}
	if err != nil || !due {
		return false
	}
	stamp := filepath.Join(dir, cachedline.PruneStamp)
	if err := os.WriteFile(stamp, nil, 0o600); err != nil {
		fmt.Fprintf(warn, "statusline: write prune stamp %s: %v\n", stamp, err)
		return false
	}
	if err := os.Chtimes(stamp, now, now); err != nil {
		fmt.Fprintf(warn, "statusline: stamp prune %s: %v\n", stamp, err)
		return false
	}
	return true
}

// workerRuns reports whether a process holds the lock path is, or is filed
// under (cachedline.LockOf).
func workerRuns(path string) (bool, error) {
	lock, ok := cachedline.LockOf(path)
	if !ok {
		return false, nil
	}
	// WorkerRuns creates an absent lock: a file with none has no worker.
	if _, err := os.Stat(lock); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("stat lock %s: %w", lock, err)
	}
	return cachedline.Files{Lock: lock}.WorkerRuns()
}

// sessionLockPath is the lock name stands for, in the paced files' private
// directory: the cache directory may be shared, where another user could hold it.
func sessionLockPath(cacheDir, name string) (string, error) {
	dir, err := cachedline.Dir(cacheDir)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name+".lock"), nil
}

// pulseLockWait bounds the wait for another render's read and write of the
// readings: past it this render adds none rather than stall its status line.
const pulseLockWait = 500 * time.Millisecond

// readPulse is the readings kept at path; an absent file holds none. failed
// names the step err came from: "read" or "parse".
func readPulse(path string) (readings []pulseReading, failed string, err error) {
	body, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, "read", err
	}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &readings); err != nil {
			return nil, "parse", err
		}
	}
	return readings, "", nil
}

// holdPulse holds the session's pulse readings, kept at path, for a render that
// adds one: two renders of one session can run at once. held is false when the
// lock could not be taken in time.
func holdPulse(runtime Runtime, sessionID, path string) (release func(), held bool) {
	release = func() {}
	lockPath, err := sessionLockPath(runtime.CacheDir, "pulse-"+sessionID)
	if err == nil {
		var lock *os.File
		lock, err = filelock.Wait("session lock", lockPath, clock.Real, clock.Bound(pulseLockWait))
		if err == nil {
			return func() {
				if err := lock.Close(); err != nil {
					fmt.Fprintf(runtime.Warn, "statusline: release pulse readings %s: %v\n", path, err)
				}
			}, true
		}
	}
	fmt.Fprintf(runtime.Warn, "statusline: pulse readings %s (adding none): %v\n", path, err)
	return release, false
}

// sweepRateLimits removes, at most once per cachedline.PruneEvery, every seat's
// snapshot not written for an hour; every reader skips one that old by its ts.
// A failed sweep is silent: the next due one retries.
func sweepRateLimits(dir string, now time.Time) {
	if !claimPrune(dir, now, io.Discard) {
		return
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "acct-") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr == nil && now.Sub(info.ModTime()) > time.Hour {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}
