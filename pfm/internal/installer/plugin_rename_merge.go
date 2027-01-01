package installer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// mergeRenamedDir merges a renamed plugin's old folder into its successor's
// through one change row; a folder that is not there is nothing to do, and a
// link or file there is a failure naming it, never a quiet skip.
func (installer *engine) mergeRenamedDir(old, target string, rename pluginRename) error {
	info, err := os.Lstat(old)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return installer.fail(fmt.Errorf("plugin rename %s → %s: %w", rename.from, rename.to, err))
	}
	if !info.IsDir() {
		return installer.fail(fmt.Errorf("plugin rename %s → %s: %s is not a directory; move it to %s by hand",
			rename.from, rename.to, old, target))
	}
	var held []string
	backup := availableBackup(target, installer.stamp)
	message := "merge " + old + " into " + target + " (" + rename.from + " is now " + rename.to + ")"
	if err := installer.change(message, func() (err error) {
		held, err = mergePluginDir(old, target, backup)
		if _, statErr := os.Lstat(backup); statErr == nil {
			installer.ok("kept conflicting files from " + old + " in " + backup)
		}
		return err
	}); err != nil {
		return installer.fail(fmt.Errorf("plugin rename %s → %s: merge %s into %s: %w",
			rename.from, rename.to, old, target, err))
	}
	for _, path := range held {
		installer.skip(
			path + " kept — a running chat on " + rename.from + " still uses it; it moves once that chat ends",
		)
	}
	return nil
}

// mergePluginDir moves entries from old to target, merging directories and
// log lines. On other name clashes the target stays active and the old entry
// is kept at the same relative path under backup. Entries held by a running
// chat stay in old until the next install after that chat ends.
func mergePluginDir(old, target, backup string) (held []string, err error) {
	busy, err := pluginEntryHeld(old, target)
	if err != nil {
		return nil, err
	}
	if busy {
		return []string{old}, nil
	}
	if err := os.MkdirAll(target, 0o700); err != nil {
		return nil, fmt.Errorf("create %s: %w", target, err)
	}
	entries, err := os.ReadDir(old)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		from, to := filepath.Join(old, entry.Name()), filepath.Join(target, entry.Name())
		if entry.IsDir() {
			if info, err := os.Lstat(to); errors.Is(err, fs.ErrNotExist) || err == nil && info.IsDir() {
				inside, err := mergePluginDir(from, to, filepath.Join(backup, entry.Name()))
				if err != nil {
					return nil, err
				}
				held = append(held, inside...)
				continue
			}
		}
		busy, err := pluginEntryHeld(from, to)
		if err != nil {
			return nil, err
		}
		if busy {
			held = append(held, from)
			continue
		}
		if err := mergePluginEntry(from, to, filepath.Join(backup, entry.Name()), entry); err != nil {
			return nil, err
		}
	}
	if len(held) != 0 {
		return held, nil
	}
	return nil, os.Remove(old)
}

// mergePluginEntry moves one entry to its active or backup path, or merges its log lines.
func mergePluginEntry(from, to, backup string, entry fs.DirEntry) error {
	info, err := os.Lstat(to)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return os.Rename(from, to)
	case err != nil:
		return err
	case pluginLogFile.MatchString(entry.Name()) && entry.Type().IsRegular() && info.Mode().IsRegular():
		if err := concatPluginLog(from, to, info.Mode().Perm()); err != nil {
			return err
		}
		return os.Remove(from)
	default:
		if err := os.MkdirAll(filepath.Dir(backup), 0o700); err != nil {
			return err
		}
		return os.Rename(from, backup)
	}
}

// pluginLogFile is a journal of rows or a rotated generation of one.
var pluginLogFile = lazyregexp.MustCompile(`\.jsonl(\.\d+)?$`)

// pluginStateFile is one session's state file, whose keeper field is the pid of
// the process that vouches for it while the chat runs.
var pluginStateFile = lazyregexp.MustCompile(`^state\..*\.json$`)

// pluginEntryHeld reports whether a live process holds from or to: the keeper a
// session's state file names, or the writer whose pid opens a folder's .lock.
func pluginEntryHeld(from, to string) (bool, error) {
	for _, path := range []string{from, to} {
		var pid int
		if pluginStateFile.MatchString(filepath.Base(path)) {
			var state struct {
				Keeper int `json:"keeper"`
			}
			content, err := readIfPresent(path)
			if err != nil {
				return false, err
			}
			if json.Unmarshal(content, &state) == nil { // a cut or foreign file names no keeper
				pid = state.Keeper
			}
		} else if info, err := os.Lstat(path); err == nil && info.IsDir() {
			lock := filepath.Join(path, ".lock")
			if info, err := os.Lstat(lock); err != nil || !info.Mode().IsRegular() {
				continue // no writer's lock
			}
			content, err := readIfPresent(lock)
			if err != nil {
				return false, err
			}
			first, _, _ := strings.Cut(strings.TrimSpace(string(content)), " ")
			pid, _ = strconv.Atoi(first) // a lock without a pid names no writer
		}
		if pid <= 0 {
			continue
		}
		if alive, err := gather.ProcessAlive(pid); err != nil || alive {
			return alive, err
		}
	}
	return false, nil
}

// readIfPresent is the content of path; nil when it is not there or no file.
func readIfPresent(path string) ([]byte, error) {
	if info, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
		return nil, nil
	}
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return content, err
}

// concatPluginLog writes from's lines, then those of to not already among them,
// over to: a journal rewritten whole by a still-loaded old plugin repeats its
// lines, so no line is stored twice.
func concatPluginLog(from, to string, mode fs.FileMode) error {
	older, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	newer, err := os.ReadFile(to)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var merged []byte
	for _, data := range [][]byte{older, newer} {
		for _, line := range strings.SplitAfter(string(data), "\n") {
			text := strings.TrimSuffix(line, "\n")
			if line == "" || seen[text] {
				continue
			}
			seen[text] = true
			merged = append(merged, text+"\n"...)
		}
	}
	return atomicfile.Write(to, merged, mode)
}
