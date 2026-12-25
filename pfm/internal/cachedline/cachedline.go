// Package cachedline is the status line's front: what one Claude Code tick of
// `pfm internal statusline` writes and prints when the chat's worker has already
// rendered its line. Every chat runs it about once a second, and most of what a
// pfm process costs is spent before main, in the start-up of the packages it is
// built from; so this package answers the tick from its own init, while those
// have not started yet, and leaves everything it cannot answer to the ordinary
// command.
//
// It starts early because of two things a change here must keep: its imports are
// few, and its path sorts before the heavy packages', since Go starts the
// packages that are ready in the order of their import paths. The test
// TestTheTickIsAnsweredBeforeTheHeavyPackagesStart holds both.
//
// This file holds the chat's paced files, which the front and the worker
// (internal/statusline, Paced) both read and write; the other files:
//   - payload.go: what a tick's stdin says: the chat's Key, its session and the model and effort recorded for it.
//   - tick.go: the tick answered from init, and Stdin, the input handed on when it was not.
package cachedline

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/filelock"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// dirName is the directory under the cache dir holding each chat's paced
// render files, suffixed with the uid that owns it; it must be that uid's own
// real directory (paths.EnsurePrivateDir), else the chat renders inline.
const dirName = "cc-sl-paced"

// Version names the cached line's format; any other reads as no cache.
const Version = 1

const (
	// PruneEvery spaces the prunes of a directory: its stamp file's mtime is the last.
	PruneEvery = time.Hour
	PruneStamp = ".pruned"
)

// Line is a chat's cached line: the last render's output, the moment it
// finished, and its error, if any (a failed render keeps the previous output).
type Line struct {
	V          int    `json:"v"`
	Output     string `json:"output"`
	FinishedAt int64  `json:"finished_at"`
	Error      string `json:"error,omitempty"`
}

// Files are one chat's paced files: Input the newest stdin, its mtime the
// chat's liveness; Out the cached Line; Lock held by the worker for its whole
// life; Meter the usage readings the worker last sent (statusline's Meter).
type Files struct{ Input, Out, Lock, Meter string }

// LockOf is the lock of the chat whose paced file, or a lock of its own, path
// is; ok=false for any other file.
func LockOf(path string) (lock string, ok bool) {
	for _, suffix := range []string{".input", ".out.json", ".lock", ".meter"} {
		if base, found := strings.CutSuffix(path, suffix); found {
			return base + ".lock", true
		}
	}
	return "", false
}

// Dir is the private directory of every chat's paced files, made when absent.
func Dir(cacheDir string) (string, error) {
	dir := filepath.Join(cacheDir, dirName+"-"+strconv.Itoa(os.Getuid()))
	if err := paths.EnsurePrivateDir("paced directory", dir); err != nil {
		return "", fmt.Errorf("paced directory refused: %w", err)
	}
	return dir, nil
}

// FilesOf are the files of the chat key names, in dir.
func FilesOf(dir, key string) Files {
	base := filepath.Join(dir, key)
	return Files{Input: base + ".input", Out: base + ".out.json", Lock: base + ".lock", Meter: base + ".meter"}
}

// WriteInput saves raw as the chat's newest input.
func (files Files) WriteInput(raw []byte) error {
	if err := atomicfile.WriteDisposable(files.Input, raw, 0o600); err != nil {
		return fmt.Errorf("write paced input %s: %w", files.Input, err)
	}
	return nil
}

// WorkerRuns reports whether a worker holds the chat's lock.
func (files Files) WorkerRuns() (bool, error) {
	lock, free, err := filelock.Take("paced lock", files.Lock)
	if err != nil || !free {
		return err == nil, err
	}
	if err := lock.Close(); err != nil {
		return false, fmt.Errorf("release paced lock %s: %w", files.Lock, err)
	}
	return false, nil
}

// ReadLine is the cached line; found=false when there is none of this version,
// an empty file included: a power cut leaves one (atomicfile.WriteDisposable).
// An unreadable or corrupt file is an error and no line.
func (files Files) ReadLine() (line Line, found bool, err error) {
	body, err := os.ReadFile(files.Out)
	if errors.Is(err, fs.ErrNotExist) || err == nil && len(body) == 0 {
		return Line{}, false, nil
	}
	if err != nil {
		return Line{}, false, fmt.Errorf("read paced line %s: %w", files.Out, err)
	}
	if err := json.Unmarshal(body, &line); err != nil {
		return Line{}, false, fmt.Errorf("decode paced line %s: %w", files.Out, err)
	}
	if line.V != Version {
		return Line{}, false, nil
	}
	return line, true, nil
}

// WriteLine caches line for the chat's next ticks.
func (files Files) WriteLine(line Line) error {
	body, err := json.Marshal(line)
	if err != nil {
		return fmt.Errorf("encode paced line %s: %w", files.Out, err)
	}
	if err := atomicfile.WriteDisposable(files.Out, body, 0o600); err != nil {
		return fmt.Errorf("write paced line %s: %w", files.Out, err)
	}
	return nil
}

// PruneDue reports whether dir's last prune is PruneEvery ago, or never was.
func PruneDue(dir string, now time.Time) (bool, error) {
	stamp := filepath.Join(dir, PruneStamp)
	info, err := os.Stat(stamp)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("stat prune stamp %s: %w", stamp, err)
	}
	return now.Sub(info.ModTime()) >= PruneEvery, nil
}
