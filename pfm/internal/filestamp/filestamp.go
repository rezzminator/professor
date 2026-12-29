// Package filestamp tells whether a file is still the one a caller read: Of is
// its stamp, equal while nobody replaced it or wrote to it. A rewrite in place
// at the same size within one mtime tick keeps the stamp: stamp only files
// whose writers append or rename a new file into place.
package filestamp

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/rezzminator/professor/pfm/internal/gather"
)

// Stamp tells a file replaced (device, inode) or rewritten in place (size,
// mtime). An absent file is the zero stamp.
type Stamp struct {
	id          gather.FileID
	size, mtime int64
}

// Of is path's stamp now. Taken before the read it stands for, it can only be
// too old, which costs a second read, never a stale answer.
func Of(path string) (Stamp, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Stamp{}, nil
	}
	if err != nil {
		return Stamp{}, fmt.Errorf("stat %s: %w", path, err)
	}
	id, err := gather.FileIDOfInfo(info)
	if err != nil {
		return Stamp{}, fmt.Errorf("identify %s: %w", path, err)
	}
	return Stamp{id: id, size: info.Size(), mtime: info.ModTime().UnixNano()}, nil
}

// String is the stamp as text, for one kept in a file: two stamps are equal as
// their texts are.
func (stamp Stamp) String() string {
	return fmt.Sprintf("%d:%d:%d:%d", stamp.id.Device, stamp.id.Inode, stamp.size, stamp.mtime)
}

// SettledBefore reports the file last written before moment.
func (stamp Stamp) SettledBefore(moment time.Time) bool { return stamp.mtime < moment.UnixNano() }

// Absent reports the stamp of no file.
func (stamp Stamp) Absent() bool { return stamp == Stamp{} }
