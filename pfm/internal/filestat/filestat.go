// Package filestat stats many listed files at once.
package filestat

import (
	"io/fs"
	"runtime"
	"sync"
	"sync/atomic"
)

// workers bounds the stats in flight: past a few the kernel's directory locks,
// not the callers, set the pace.
const workers = 8

// chunk is how many files a worker takes at a time.
const chunk = 128

// Info is one entry's answer.
type Info struct {
	fs.FileInfo
	Err error
}

// Entries stats every entry and returns the answers in the entries' order.
func Entries(entries []fs.DirEntry) []Info {
	infos := make([]Info, len(entries))
	var next atomic.Int64
	stat := func() {
		for {
			end := int(next.Add(chunk))
			start := end - chunk
			if start >= len(entries) {
				return
			}
			for index := start; index < min(end, len(entries)); index++ {
				infos[index].FileInfo, infos[index].Err = entries[index].Info()
			}
		}
	}
	var running sync.WaitGroup
	for range min(workers, runtime.GOMAXPROCS(0), len(entries)/chunk) {
		running.Go(stat)
	}
	stat()
	running.Wait()
	return infos
}
