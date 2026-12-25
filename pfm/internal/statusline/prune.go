package statusline

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/rezzminator/professor/pfm/internal/cachedline"
)

// pruneStaleFiles removes, at most once per cachedline.PruneEvery, every file in dir not
// written for maxAge, then the oldest of the rest until they fit in maxBytes.
// A failure is told on warn and leaves the file for the next prune.
func pruneStaleFiles(dir string, now time.Time, maxAge time.Duration, maxBytes int64, warn io.Writer) {
	due, err := cachedline.PruneDue(dir, now)
	if err != nil {
		fmt.Fprintf(warn, "statusline: %v\n", err)
	}
	if err != nil || !due {
		return
	}
	stamp := filepath.Join(dir, cachedline.PruneStamp)
	if err := os.WriteFile(stamp, nil, 0o600); err != nil {
		fmt.Fprintf(warn, "statusline: write prune stamp %s: %v\n", stamp, err)
		return
	}
	if err := os.Chtimes(stamp, now, now); err != nil {
		fmt.Fprintf(warn, "statusline: stamp prune %s: %v\n", stamp, err)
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
