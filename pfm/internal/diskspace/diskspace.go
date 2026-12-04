// Package diskspace sizes the volume that holds a path and says whether it is
// under the floor pfm warns at; the status line's alarm and pfm doctor's disk
// row both read it, so the threshold has one home.
//
//   - Floor: the free bytes under which a volume is low, 25 GiB.
//   - Of: the seam sizing the volume holding a path; tests replace it.
//   - Volume.Low: the one below-floor decision.
//   - GB: a byte count in whole gigabytes, "18 GB".
package diskspace

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// Floor is the free space, in bytes, under which a full disk is near enough
// to stop Claude Code saving transcripts.
const Floor int64 = 25 * 1024 * 1024 * 1024

// Volume is one volume's size: the bytes free to the user, the bytes in
// total, and the device number two paths share when one volume holds both.
type Volume struct {
	Free, Total int64
	Device      uint64
}

// Low reports a volume under the floor.
func (volume Volume) Low() bool { return volume.Free < Floor }

// Of sizes the volume holding path: the nearest existing ancestor when path
// itself is not there yet. Tests replace it; production never does.
var Of = sizeOf

func sizeOf(path string) (Volume, error) {
	existing := path
	for {
		info, err := os.Stat(existing)
		if err == nil {
			var statfs unix.Statfs_t
			if err := unix.Statfs(existing, &statfs); err != nil {
				return Volume{}, fmt.Errorf("statfs %s: %w", existing, err)
			}
			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				return Volume{}, fmt.Errorf("stat %s: no device number", existing)
			}
			// The conversions are needed on darwin, where Bsize is uint32 and Dev int32.
			block := int64(statfs.Bsize) //nolint:unconvert // linux's Bsize is already int64
			return Volume{
				Free:   int64(statfs.Bavail) * block,
				Total:  int64(statfs.Blocks) * block,
				Device: uint64(stat.Dev), //nolint:unconvert // linux's Dev is already uint64
			}, nil
		}
		parent := filepath.Dir(existing)
		if !errors.Is(err, fs.ErrNotExist) || parent == existing {
			return Volume{}, fmt.Errorf("stat %s: %w", existing, err)
		}
		existing = parent
	}
}

// GB is bytes in whole gigabytes, rounded down so a volume under the floor
// never reads as the floor: 18 GB.
func GB(bytes int64) string { return fmt.Sprintf("%d GB", bytes/(1024*1024*1024)) }
