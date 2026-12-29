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

// mergePluginDir moves the folder old to target: renamed when target is
// absent; else each entry target lacks moves in, a folder both hold merges the
// same way, a log both hold (pluginLogFile) becomes old's lines then target's,
// and any other entry both hold stays target's (the newer); then old goes. What
// a running chat still holds on either side (pluginEntryHeld) stays in old,
// named in held: the plugin's own migration at load (src/rename.ts), or the
// next install, moves it once that chat ends.
func mergePluginDir(old, target string) (held []string, err error) {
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
				inside, err := mergePluginDir(from, to)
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
		if err := mergePluginEntry(from, to, entry); err != nil {
			return nil, err
		}
	}
	if len(held) != 0 {
		return held, nil
	}
	return nil, os.Remove(old)
}

// mergePluginEntry moves one entry of a retired folder, no folder target holds
// too, to its successor's path to, or drops it for the newer one there.
func mergePluginEntry(from, to string, entry fs.DirEntry) error {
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
	}
	return os.RemoveAll(from)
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
