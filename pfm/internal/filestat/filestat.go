// Package filestat lists and stats the files of a directory tree at once.
package filestat

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// workers bounds the directories read at a time: past a few the kernel's
// directory locks, not the callers, set the pace.
const workers = 4

// File is one file found, as it stands on disk.
type File struct {
	Path    string
	Size    int64
	MTimeNS int64
}

// Unread is one place Walk could not look at; Dir says it is a directory.
type Unread struct {
	Path string
	Dir  bool
	Err  error
}

// listing is what one directory held.
type listing struct {
	files  []File
	dirs   []string
	unread []Unread
}

// Walk lists every file under root, itself levels deep at most (0: any depth),
// whose name want accepts, in no order. It descends no symlink but root and
// lists none. What it cannot read is an entry of unread, the rest still listed;
// its one error is ctx's. Each file is stat'ed from its open directory, which
// spares the kernel the whole path per file.
func Walk(
	ctx context.Context, root string, levels int, want func(name string) bool,
) (files []File, unread []Unread, err error) {
	dirs := []string{root}
	for level := 1; len(dirs) > 0; level++ {
		listings := make([]listing, len(dirs))
		eachIndex(len(dirs), func(index int) {
			if ctx.Err() == nil {
				listings[index] = readDirectory(dirs[index], want)
			}
		})
		if err := ctx.Err(); err != nil {
			return files, unread, err
		}
		dirs = nil
		for index := range listings {
			files = append(files, listings[index].files...)
			unread = append(unread, listings[index].unread...)
			if levels == 0 || level < levels {
				dirs = append(dirs, listings[index].dirs...)
			}
		}
	}
	return files, unread, nil
}

// eachIndex runs do for every index below count, a few at a time.
func eachIndex(count int, do func(index int)) {
	var next atomic.Int64
	work := func() {
		for index := int(next.Add(1)) - 1; index < count; index = int(next.Add(1)) - 1 {
			do(index)
		}
	}
	var running sync.WaitGroup
	for range min(workers, runtime.GOMAXPROCS(0), count) - 1 {
		running.Go(work)
	}
	work()
	running.Wait()
}

func readDirectory(dir string, want func(name string) bool) (found listing) {
	open, err := os.Open(dir)
	if err != nil {
		found.unread = []Unread{{Path: dir, Dir: true, Err: err}}
		return found
	}
	entries, err := open.ReadDir(-1)
	if err != nil {
		found.unread = append(found.unread, Unread{Path: dir, Dir: true, Err: err})
	}
	wanted := 0
	for _, entry := range entries {
		if !entry.IsDir() && want(entry.Name()) {
			wanted++
		}
	}
	found.files = make([]File, 0, wanted)
	handle := int(open.Fd())
	for _, entry := range entries {
		switch {
		case entry.IsDir():
			found.dirs = append(found.dirs, filepath.Join(dir, entry.Name()))
		case entry.Type()&fs.ModeSymlink == 0 && want(entry.Name()):
			path := filepath.Join(dir, entry.Name())
			file, err := statIn(handle, entry.Name(), path)
			if err != nil {
				found.unread = append(found.unread, Unread{Path: path, Err: err})
				continue
			}
			found.files = append(found.files, file)
		}
	}
	if err := open.Close(); err != nil {
		found.unread = append(found.unread, Unread{Path: dir, Dir: true, Err: err})
	}
	return found
}

// statIn is os.Lstat of path, asked by name in its open directory. A path too
// long for any caller to open is refused as os.Lstat refuses it.
func statIn(dir int, name, path string) (File, error) {
	var stat unix.Stat_t
	err := error(unix.ENAMETOOLONG)
	if len(path) < unix.PathMax {
		err = unix.EINTR
		for errors.Is(err, unix.EINTR) {
			err = unix.Fstatat(dir, name, &stat, unix.AT_SYMLINK_NOFOLLOW)
		}
	}
	if err != nil {
		return File{}, &fs.PathError{Op: "lstat", Path: path, Err: err}
	}
	return File{Path: path, Size: stat.Size, MTimeNS: stat.Mtim.Nano()}, nil
}
