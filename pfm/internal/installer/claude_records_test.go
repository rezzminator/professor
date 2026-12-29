package installer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRecordMemoLoadsAFileAgainOnlyOnceItChanged(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "record.json")
	memo := recordMemo[int]{}
	loads := 0
	broken := errors.New("unreadable")
	var failWith error
	load := func() (int, error) {
		loads++
		return loads, failWith
	}
	expect := func(step string, want int, wantErr error) {
		t.Helper()
		got, err := memo.read(path, load)
		if got != want || !errors.Is(err, wantErr) {
			t.Fatalf("%s: read = %d, %v; want %d, %v", step, got, err, want, wantErr)
		}
	}
	write := func(content string) {
		t.Helper()
		next := path + ".next"
		must(t, os.WriteFile(next, []byte(content), 0o600))
		must(t, os.Rename(next, path))
	}

	expect("absent file", 1, nil)
	expect("still absent", 2, nil)
	write("{}")
	failWith = broken
	expect("failed read", 3, broken)
	failWith = nil
	expect("after a failed read", 4, nil)
	expect("unchanged file", 4, nil)
	write("[]") // same size, another file
	expect("replaced file", 5, nil)
	must(t, os.WriteFile(path, []byte("[1]"), 0o600))
	expect("rewritten in place", 6, nil)
	must(t, os.Chmod(path, 0o400))
	expect("another mode", 7, nil)
	expect("unchanged again", 7, nil)
}
