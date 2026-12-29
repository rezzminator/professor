package filestamp

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestMain(m *testing.M) { os.Exit(testjail.Run(m)) }

// TestStampChangesWithEveryWriteAndReplacement: a stamp holds while nobody
// touched the file, and an append, a rewrite to the same size, a replacement
// and a removal each change it.
func TestStampChangesWithEveryWriteAndReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	written := time.Unix(1_790_000_000, 0)
	put := func(name, body string, at time.Time) {
		t.Helper()
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(name, at, at); err != nil {
			t.Fatal(err)
		}
	}
	last, err := Of(path)
	if err != nil || !last.Absent() {
		t.Fatalf("stamp of no file = %+v, %v; want the absent one", last, err)
	}
	for _, step := range []struct {
		name    string
		change  func() error
		changed bool
	}{
		{"created", func() error { put(path, "one", written); return nil }, true},
		{"untouched", func() error { return nil }, false},
		{"grown at the same mtime", func() error { put(path, "one two", written); return nil }, true},
		{"rewritten to the same size", func() error { put(path, "two one", written.Add(time.Nanosecond)); return nil }, true},
		{"replaced by its twin", func() error {
			put(path+".new", "two one", written.Add(time.Nanosecond))
			return os.Rename(path+".new", path)
		}, true},
		{"removed", func() error { return os.Remove(path) }, true},
	} {
		if err := step.change(); err != nil {
			t.Fatal(err)
		}
		stamp, err := Of(path)
		if err != nil || (stamp != last) != step.changed || (stamp.String() != last.String()) != step.changed {
			t.Fatalf("%s: %+v after %+v, %v; want changed %v", step.name, stamp, last, err, step.changed)
		}
		if step.name == "created" && (stamp.SettledBefore(written) || !stamp.SettledBefore(written.Add(1))) {
			t.Fatalf("a file written at %v is settled at that moment, or not after it", written)
		}
		last = stamp
	}
	if _, err := Of(path + "\x00"); err == nil {
		t.Fatal("a path no file can have reads as an absent file, want its error")
	}
}
