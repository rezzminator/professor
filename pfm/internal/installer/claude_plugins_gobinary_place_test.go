package installer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// TestGoPluginLockHeldByAPid: a lock naming its holder is judged by that
// process, however old; one whose holder is gone is taken over at once.
func TestGoPluginLockHeldByAPid(t *testing.T) {
	for _, test := range []struct {
		name string
		pid  int
		age  time.Duration
		want bool
	}{
		{"a live holder past the stale bound", os.Getpid(), 2 * goPluginLockStale, false},
		{"a gone holder", 1 << 30, 0, true},
		{"no holder yet", 0, 0, false},
		{"no holder past the stale bound", 0, 2 * goPluginLockStale, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			lock := filepath.Join(t.TempDir(), ".install.lock")
			if err := os.Mkdir(lock, 0o700); err != nil {
				t.Fatal(err)
			}
			if test.pid != 0 {
				writeFixture(t, filepath.Join(lock, "pid"), strconv.Itoa(test.pid)+"\n")
			}
			at := time.Now().Add(-test.age)
			if err := os.Chtimes(lock, at, at); err != nil {
				t.Fatal(err)
			}
			if err := takeGoPluginLock(lock, true); (err == nil) != test.want {
				t.Fatalf("take = %v, want taken=%v", err, test.want)
			}
			if !test.want {
				return
			}
			if got := readFixture(t, filepath.Join(lock, "pid")); got != strconv.Itoa(os.Getpid())+"\n" {
				t.Fatalf("recorded holder %q", got)
			}
			if err := removeGoPluginLock(lock); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(lock); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("lock left behind: %v", err)
			}
		})
	}
}
