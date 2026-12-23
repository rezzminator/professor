package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/gather"
)

// goPluginLockStale is the wrapper's own bound past which a lock is a killed
// run's (callmeter's libexec lock_is_stale); a lock naming its holder's pid is
// judged by that process instead.
const goPluginLockStale = 120 * time.Second

// placeGoPluginBinary renames built over binary, executable, holding the
// wrapper's download lock: no download moves a release
// binary over the build, and no other install places at once. With keepPrev
// the binary in place is first hard-linked to binary.prev through a name in
// built's own scratch dir, so the rollback is whole at every moment.
func placeGoPluginBinary(plugin goBinaryPlugin, built, binary string, keepPrev bool) (err error) {
	lock := plugin.lock(binary)
	if err := takeGoPluginLock(lock, plugin.lockPID); err != nil {
		return fmt.Errorf("place %s: %w — rerun pfm install --yes", binary, err)
	}
	defer func() {
		if removeErr := removeGoPluginLock(lock); removeErr != nil {
			err = errors.Join(err, fmt.Errorf("release the plugin lock %s: %w", lock, removeErr))
		}
	}()
	if err := os.Chmod(built, plugin.mode); err != nil {
		return fmt.Errorf("make %s executable: %w", built, err)
	}
	if keepPrev {
		staged := filepath.Join(filepath.Dir(built), filepath.Base(binary)+".prev")
		if err := os.Link(binary, staged); err != nil {
			return fmt.Errorf("keep %s as the rollback: %w", binary, err)
		}
		if err := os.Rename(staged, binary+".prev"); err != nil {
			return fmt.Errorf("keep %s as the rollback: %w", binary, err)
		}
	}
	if err := os.Rename(built, binary); err != nil {
		return fmt.Errorf("place %s: %w", binary, err)
	}
	return nil
}

// takeGoPluginLock makes the lock directory, taking over a killed run's once; a
// live holder is an error naming it. withPID records this process in it.
func takeGoPluginLock(lock string, withPID bool) error {
	err := os.Mkdir(lock, 0o700)
	if errors.Is(err, fs.ErrExist) {
		stale, staleErr := goPluginLockStaleAt(lock)
		if staleErr != nil {
			return fmt.Errorf("lock %s: %w", lock, errors.Join(err, staleErr))
		}
		if !stale {
			return fmt.Errorf("lock %s held by a plugin download or another pfm install", lock)
		}
		if err := removeGoPluginLock(lock); err != nil {
			return fmt.Errorf("take over the stale lock %s: %w", lock, err)
		}
		err = os.Mkdir(lock, 0o700)
	}
	if err != nil || !withPID {
		return err
	}
	if err := os.WriteFile(filepath.Join(lock, "pid"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		return errors.Join(fmt.Errorf("record the holder of lock %s: %w", lock, err), removeGoPluginLock(lock))
	}
	return nil
}

// goPluginLockStaleAt reports whether lock is a killed run's: its recorded
// holder is gone, or, naming none, it is past goPluginLockStale.
func goPluginLockStaleAt(lock string) (bool, error) {
	raw, err := os.ReadFile(filepath.Join(lock, "pid"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && pid > 0 {
		alive, err := gather.ProcessAlive(pid)
		return !alive && err == nil, err
	}
	info, err := os.Stat(lock)
	if err != nil {
		return false, err
	}
	return time.Since(info.ModTime()) >= goPluginLockStale, nil
}

// removeGoPluginLock removes the lock directory and its pid file; one already gone is no error.
func removeGoPluginLock(lock string) error {
	for _, path := range []string{filepath.Join(lock, "pid"), lock} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// linkGoPluginBinary points the plugin's stable link bin/{plugin} at binary's version.
func (installer *engine) linkGoPluginBinary(plugin goBinaryPlugin, binary string) error {
	if !plugin.stableLink {
		return nil
	}
	version := filepath.Dir(binary)
	link := filepath.Join(filepath.Dir(version), filepath.Base(binary))
	target := filepath.Join(filepath.Base(version), filepath.Base(binary))
	// An unreadable or regular entry is replaced, as the wrapper does.
	if current, err := os.Readlink(link); err == nil && current == target {
		return nil
	}
	return installer.change("point "+link+" at "+target, func() error { return atomicfile.Symlink(link, target) })
}

// goPluginBuildEnvironment is the inherited environment without
// goPluginEnvDropped, plus goPluginEnvPinned: the static binary the wrapper runs.
func goPluginBuildEnvironment() []string {
	inherited := os.Environ()
	environment := make([]string, 0, len(inherited)+len(goPluginEnvPinned))
	for _, entry := range inherited {
		name, _, _ := strings.Cut(entry, "=")
		dropped := false
		for _, drop := range goPluginEnvDropped {
			dropped = dropped || name == drop
		}
		if !dropped {
			environment = append(environment, entry)
		}
	}
	return append(environment, goPluginEnvPinned...)
}

// goPluginExecutable reports whether binary is a file the wrapper runs: one
// that is not executable it would replace with a download.
func goPluginExecutable(binary string) bool {
	info, err := os.Stat(binary)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}
