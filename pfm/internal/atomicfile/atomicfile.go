// Package atomicfile is the one atomic file writer: every file pfm replaces
// whole — config, caches, crumbs, receipts, staged assets — goes through Write,
// so a reader sees the old content or the new, never a torn write, and a
// failure leaves the old file and no scratch behind. ReadRegular is its
// reader side for a file an operator may have replaced with a FIFO or a folder.
package atomicfile

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// removeScratch deletes an unpublished scratch file; a variable so a test can
// make the removal fail and watch the failure surface.
var removeScratch = os.Remove

// Write replaces path with content in one rename: a scratch file beside path
// (".<name>.tmp-*", so the rename never crosses a filesystem) is written, given
// mode's permission bits, synced and closed, then renamed over path. A missing
// parent directory is created 0o700; a caller that wants a wider directory
// creates it first.
func Write(path string, content []byte, mode fs.FileMode) (err error) {
	return publish(path, mode, func(scratch *os.File) error {
		_, err := scratch.Write(content)
		return err
	})
}

// WriteDisposable is Write without the sync, for a file the next run makes again
// (a cached line, a render's crumb): a reader still sees the old content or the
// new, but a power cut can leave it empty, so its reader treats an empty file as
// none. A sync costs a disk write, and the status line writes several each second.
func WriteDisposable(path string, content []byte, mode fs.FileMode) error {
	return publishIf(path, mode, func(scratch *os.File) error {
		_, err := scratch.Write(content)
		return err
	}, publishing{disposable: true})
}

// WriteIf is Write with a precondition checked last: unchanged runs once the
// scratch is synced and closed, just before the rename, and its error leaves
// path as it was and no scratch behind, returned wrapped so errors.Is matches.
func WriteIf(path string, content []byte, mode fs.FileMode, unchanged func() error) error {
	return publishIf(path, mode, func(scratch *os.File) error {
		_, err := scratch.Write(content)
		return err
	}, publishing{unchanged: unchanged})
}

// Create publishes a complete file only if path is still absent. It never
// replaces a concurrently created file or follows a destination symlink.
func Create(path string, content []byte, mode fs.FileMode) error {
	return publish(path, mode, func(scratch *os.File) error { _, err := scratch.Write(content); return err }, true)
}

// ErrTooLarge reports a WriteFrom stream that ran past its limit; the target
// is left untouched and no scratch remains.
var ErrTooLarge = errors.New("content exceeds the size limit")

// WriteFrom streams r into path with Write's guarantees, never holding the
// whole body in memory. limit > 0 caps the stream: one byte past it is
// ErrTooLarge and nothing is published. It returns the bytes published.
func WriteFrom(path string, r io.Reader, mode fs.FileMode, limit int64) (written int64, err error) {
	err = publish(path, mode, func(scratch *os.File) error {
		source := r
		if limit > 0 {
			source = io.LimitReader(r, limit+1)
		}
		n, copyErr := io.Copy(scratch, source)
		written = n
		if copyErr != nil {
			return copyErr
		}
		if limit > 0 && n > limit {
			return fmt.Errorf("%w (%d bytes)", ErrTooLarge, limit)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return written, nil
}

// publish is the one scratch-then-rename sequence Write and WriteFrom share:
// fill writes the scratch file, which is then synced, closed and renamed over
// path; any failure removes the scratch and leaves path as it was.
func publish(path string, mode fs.FileMode, fill func(*os.File) error, exclusive ...bool) error {
	return publishIf(path, mode, fill, publishing{exclusive: len(exclusive) > 0 && exclusive[0]})
}

// publishing is how publishIf departs from Write.
type publishing struct {
	// unchanged, when set, runs after the scratch is closed and before it is
	// published: its error publishes nothing.
	unchanged func() error
	// exclusive publishes only while path is absent.
	exclusive bool
	// disposable skips the sync.
	disposable bool
}

// publishIf is publish with its departures.
func publishIf(path string, mode fs.FileMode, fill func(*os.File) error, how publishing) (err error) {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("write %s: create directory: %w", path, err)
	}
	scratch, err := os.CreateTemp(directory, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("write %s: create scratch: %w", path, err)
	}
	scratchPath := scratch.Name()
	published := false
	defer func() {
		if published {
			return
		}
		if removeErr := removeScratch(scratchPath); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("write %s: remove scratch %s: %w", path, scratchPath, removeErr))
		}
	}()
	if err := scratch.Chmod(mode.Perm()); err != nil {
		_ = scratch.Close()
		return fmt.Errorf("write %s: set mode: %w", path, err)
	}
	if err := fill(scratch); err != nil {
		_ = scratch.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if !how.disposable {
		if err := scratch.Sync(); err != nil {
			_ = scratch.Close()
			return fmt.Errorf("write %s: sync: %w", path, err)
		}
	}
	if err := scratch.Close(); err != nil {
		return fmt.Errorf("write %s: close scratch: %w", path, err)
	}
	if how.unchanged != nil {
		if err := how.unchanged(); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
	}
	if how.exclusive {
		if err := os.Link(scratchPath, path); err != nil {
			return fmt.Errorf("create %s: publish: %w", path, err)
		}
		if err := removeScratch(scratchPath); err != nil {
			return fmt.Errorf("create %s: remove scratch: %w", path, err)
		}
		published = true
		return nil
	}
	if err := os.Rename(scratchPath, path); err != nil {
		return fmt.Errorf("write %s: replace: %w", path, err)
	}
	published = true
	return nil
}

// WriteScratch writes a disposable file in directory and returns its path and
// cleanup. The file is never published over a durable target, so it needs no
// rename or directory sync.
func WriteScratch(directory, pattern string, content []byte) (path string, cleanup func(), err error) {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", nil, fmt.Errorf("create scratch directory %s: %w", directory, err)
	}
	file, err := os.CreateTemp(directory, pattern)
	if err != nil {
		return "", nil, fmt.Errorf("create scratch file: %w", err)
	}
	path = file.Name()
	cleanup = func() { _ = os.Remove(path) }
	if _, err := file.Write(content); err != nil {
		closeErr := file.Close()
		cleanup()
		return "", nil, fmt.Errorf("write scratch file: %w", errors.Join(err, closeErr))
	}
	if err := file.Close(); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("close scratch file: %w", err)
	}
	return path, cleanup, nil
}

// LinkStagePrefix names the entry Symlink and SymlinkOverDir stage beside a
// target; a crash can leave one behind (SymlinkOverDir: the displaced
// directory). The Codex command preview skips one, and pfm install removes one
// older than ten minutes from the registry directories it manages; no other
// reader skips it.
const LinkStagePrefix = ".pfm-link-"

// Symlink replaces a managed link atomically, so readers see the old or new target.
func Symlink(target, source string) (err error) {
	temporary, err := os.CreateTemp(filepath.Dir(target), LinkStagePrefix+"*")
	if err != nil {
		return fmt.Errorf("stage global link %s: %w", target, err)
	}
	name := temporary.Name()
	defer func() {
		if removeErr := os.Remove(name); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("remove staged global link %s: %w", name, removeErr))
		}
	}()
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close staged global link %s: %w", name, err)
	}
	if err := os.Remove(name); err != nil {
		return fmt.Errorf("prepare global link %s: %w", name, err)
	}
	if err := os.Symlink(source, name); err != nil {
		return fmt.Errorf("stage global link %s -> %s: %w", name, source, err)
	}
	if err := os.Rename(name, target); err != nil {
		return fmt.Errorf("replace global link %s -> %s: %w", target, source, err)
	}
	return nil
}

// ReadRegular reads path through any symlink, opening it without waiting on a
// FIFO and checking the opened descriptor rather than a racy pathname stat: a
// FIFO, a socket or a device is a *PathError "not a regular file", a folder
// one wrapping EISDIR, each naming path. A missing path wraps fs.ErrNotExist.
func ReadRegular(path string) (raw []byte, info fs.FileInfo, result error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	info, err = file.Stat()
	if err != nil {
		return nil, nil, fmt.Errorf("inspect %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		cause := errors.New("not a regular file")
		if info.IsDir() {
			cause = syscall.EISDIR
		}
		return nil, nil, &os.PathError{Op: "read", Path: path, Err: cause}
	}
	raw, err = io.ReadAll(file)
	if err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", path, err)
	}
	return raw, info, nil
}
