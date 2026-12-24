package installer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/gather"
)

// TestGoPluginLockHeldByAPid: a lock naming its holder is judged by that
// process, however old; one whose holder is gone is taken over at once.
func TestGoPluginLockHeldByAPid(t *testing.T) {
	for _, test := range []struct {
		name string
		pid  int
		age  time.Duration
		want bool
		// recorded is how long ago the pid file was written; this test
		// process, the only live pid, started after any time long past.
		recorded time.Duration
		// beforeStart instead dates the record that long before this process
		// started.
		beforeStart time.Duration
	}{
		{"a live holder past the stale bound", os.Getpid(), 2 * goPluginLockStale, false, 0, 0},
		{"a live pid reused since the record", os.Getpid(), 0, true, 24 * 365 * time.Hour, 0},
		{"a gone holder", 1 << 30, 0, true, 0, 0},
		{"no holder yet", 0, 0, false, 0, 0},
		{"no holder past the stale bound", 0, 2 * goPluginLockStale, true, 0, 0},
		{"a holder started within the slack of its record", os.Getpid(), 0, false, 0, goPluginHolderSlack - time.Second},
		{"a holder started past the slack of its record", os.Getpid(), 0, true, 0, goPluginHolderSlack + time.Second},
	} {
		t.Run(test.name, func(t *testing.T) {
			lock := filepath.Join(t.TempDir(), ".install.lock")
			if err := os.Mkdir(lock, 0o700); err != nil {
				t.Fatal(err)
			}
			if test.pid != 0 {
				record := filepath.Join(lock, "pid")
				writeFixture(t, record, strconv.Itoa(test.pid)+"\n")
				written := time.Now().Add(-test.recorded)
				if test.beforeStart != 0 {
					procs, ok := gather.NewProcFS("").(gather.ProcStart)
					if !ok {
						t.Fatal("this process table has no start clock")
					}
					started, err := procs.Started(os.Getpid())
					if err != nil {
						t.Fatal(err)
					}
					written = started.Add(-test.beforeStart)
				}
				if err := os.Chtimes(record, written, written); err != nil {
					t.Fatal(err)
				}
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

// An install that judged a lock stale before another took it over leaves the
// winner's lock in place; a lock released meanwhile is taken.
func TestGoPluginLockTakeoverJudgesAgain(t *testing.T) {
	lock := filepath.Join(t.TempDir(), ".install.lock")
	if err := takeOverGoPluginLock(lock); err != nil {
		t.Fatalf("take over a released lock: %v", err)
	}
	record := filepath.Join(lock, "pid")
	writeFixture(t, record, strconv.Itoa(os.Getpid())+"\n")
	err := takeOverGoPluginLock(lock)
	want := "lock " + lock + " held by a plugin download or another pfm install"
	if err == nil || err.Error() != want {
		t.Fatalf("take over a lock just taken = %v, want %q", err, want)
	}
	if got := readFixture(t, record); got != strconv.Itoa(os.Getpid())+"\n" {
		t.Fatalf("the winner's holder record = %q", got)
	}

	// An install already taking a lock of this parent over is not waited for.
	parent, err := os.Open(filepath.Dir(lock))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := parent.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := syscall.Flock(int(parent.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	err = takeOverGoPluginLock(lock)
	want = "lock " + lock + " being taken over by another pfm install: " + syscall.EWOULDBLOCK.Error()
	if err == nil || err.Error() != want {
		t.Fatalf("take over while another install does = %v, want %q", err, want)
	}
}
