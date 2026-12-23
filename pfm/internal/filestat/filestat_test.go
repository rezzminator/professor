package filestat

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// TestEntriesAnswersInTheEntriesOrder: past one worker's share each entry still
// gets its own answer at its own position, a file gone since the listing its
// error, and an empty listing none.
func TestEntriesAnswersInTheEntriesOrder(t *testing.T) {
	if infos := Entries(nil); len(infos) != 0 {
		t.Fatalf("Entries(nil) = %v, want no answer", infos)
	}
	dir := t.TempDir()
	const count = 3*chunk + 1
	for size := range count {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%04d", size)), make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	const gone = chunk + 7
	if err := os.Remove(filepath.Join(dir, entries[gone].Name())); err != nil {
		t.Fatal(err)
	}
	infos := Entries(entries)
	if len(infos) != count {
		t.Fatalf("Entries() gave %d answers for %d entries", len(infos), count)
	}
	for position, info := range infos {
		if position == gone {
			if !errors.Is(info.Err, fs.ErrNotExist) {
				t.Fatalf("answer %d error = %v, want the removed file's not-exist", position, info.Err)
			}
			continue
		}
		if info.Err != nil || info.Name() != fmt.Sprintf("%04d", position) || info.Size() != int64(position) {
			t.Fatalf(
				"answer %d = %v err=%v, want file %04d of %d bytes",
				position,
				info.FileInfo,
				info.Err,
				position,
				position,
			)
		}
	}
}
