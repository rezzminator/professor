// Package filestat lists a directory tree's files with their sizes and times,
// reading directories and files side by side.
package filestat

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
)

// workers bounds the reads in flight: past a few the kernel's directory locks,
// not the callers, set the pace.
const workers = 8

// A worker takes this many directories or files at a time.
const (
	dirChunk  = 4
	fileChunk = 128
)

// File is one listed file.
type File struct {
	Path string
	fs.FileInfo
}

// Unread is a directory or file the walk could not read.
type Unread struct {
	Path string
	Dir  bool
	Err  error
}

// AllLevels descends the whole tree.
const AllLevels = -1

// Walk lists the files under root whose name keep accepts, root's own and those
// of the directories up to levels below it, in no promised order. It follows
// root when that is a symlink and no link under it. A directory or file it
// cannot read is one Unread and the walk goes on; a cancelled ctx cuts it
// short, which only the caller's own look at ctx tells.
func Walk(ctx context.Context, root string, levels int, keep func(name string) bool) ([]File, []Unread) {
	var unread []Unread
	var paths []string
	var entries []fs.DirEntry
	for dirs := []string{root}; len(dirs) > 0 && ctx.Err() == nil; levels-- {
		read := make([][]fs.DirEntry, len(dirs))
		errs := make([]error, len(dirs))
		Each(len(dirs), dirChunk, func(index int) { read[index], errs[index] = os.ReadDir(dirs[index]) })
		var below []string
		for index, dir := range dirs {
			if errs[index] != nil {
				unread = append(unread, Unread{Path: dir, Dir: true, Err: errs[index]})
			}
			for _, entry := range read[index] {
				switch {
				case entry.IsDir():
					if levels != 0 {
						below = append(below, filepath.Join(dir, entry.Name()))
					}
				case entry.Type()&fs.ModeSymlink == 0 && keep(entry.Name()):
					paths = append(paths, filepath.Join(dir, entry.Name()))
					entries = append(entries, entry)
				}
			}
		}
		dirs = below
	}
	files := make([]File, len(entries))
	errs := make([]error, len(entries))
	Each(len(entries), fileChunk, func(index int) {
		files[index].Path = paths[index]
		files[index].FileInfo, errs[index] = entries[index].Info()
	})
	listed := files[:0]
	for index, err := range errs {
		if err != nil {
			unread = append(unread, Unread{Path: paths[index], Err: err})
			continue
		}
		listed = append(listed, files[index])
	}
	return listed, unread
}

// Each calls do for every index below count, chunk at a time, on up to workers
// goroutines beside the caller's.
func Each(count, chunk int, do func(index int)) {
	var next atomic.Int64
	work := func() {
		for {
			end := int(next.Add(int64(chunk)))
			start := end - chunk
			if start >= count {
				return
			}
			for index := start; index < min(end, count); index++ {
				do(index)
			}
		}
	}
	var running sync.WaitGroup
	for range min(workers, runtime.GOMAXPROCS(0), count/chunk) {
		running.Go(work)
	}
	work()
	running.Wait()
}
