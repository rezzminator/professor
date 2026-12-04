package herdr

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func TestErrorLogRefusesFIFOsWithoutBlocking(t *testing.T) {
	for _, read := range []bool{false, true} {
		t.Run(map[bool]string{false: "append", true: "read"}[read], func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "fifo.log")
			if err := syscall.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				if read {
					_, err := RecentErrors(dir, time.Time{})
					done <- err
				} else {
					done <- AppendError(dir, "fifo", time.Now(), "message")
				}
			}()
			// Release an unfixed blocking open so the red regression leaves no
			// worker behind. Opening both ends never blocks, even without peers.
			t.Cleanup(func() {
				rescue, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
				if err != nil {
					t.Error(err)
					return
				}
				if read {
					if _, err := rescue.WriteString("malformed\n"); err != nil {
						t.Error(err)
					}
				}
				if err := rescue.Close(); err != nil {
					t.Error(err)
				}
			})
			err, _ := testwait.Receive(t, "the FIFO log refused instead of blocking", done)
			want := map[bool]string{false: "herdr error log: {dir}/fifo.log is not a regular file", true: "herdr error log: open {dir}/fifo.log: herdr error log is not a regular file"}[read]
			if got := strings.ReplaceAll(fmt.Sprint(err), dir, "{dir}"); got != want {
				t.Fatalf("FIFO error = %q, want %q", got, want)
			}
		})
	}
}

func TestErrorLogRoundTripsRecentErrorsNewestFirst(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "herdr")
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	for _, line := range []struct {
		session string
		at      time.Time
		message string
	}{
		{"cc-1", now.Add(-48 * time.Hour), "old"},
		{"cc-1", now.Add(-time.Hour), "name pane w1:p1 \"x\":\nrefused code 7"},
		{"cc-2", now.Add(-time.Minute), "lock timed out"},
	} {
		if err := AppendError(dir, line.session, line.at, line.message); err != nil {
			t.Fatal(err)
		}
	}
	got, err := RecentErrors(dir, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Session != "cc-2" || got[0].Message != "lock timed out" ||
		got[1].Session != "cc-1" || got[1].Message != "name pane w1:p1 \"x\": refused code 7" {
		t.Fatalf("RecentErrors = %+v, want cc-2 then cc-1 with newlines folded", got)
	}
}

func TestErrorLogNamesWhatIsBroken(t *testing.T) {
	dir := t.TempDir()
	if got, err := RecentErrors(filepath.Join(dir, "absent"), time.Time{}); err != nil || got != nil {
		t.Fatalf("RecentErrors(missing dir) = %v, %v, want none", got, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cc-1.log"), []byte("garbage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RecentErrors(dir, time.Time{}); err == nil {
		t.Fatal("RecentErrors over a malformed line returned no error")
	}
	// A session name that is a path would write outside the log directory.
	logs := filepath.Join(dir, "logs")
	for _, session := range []string{"a/b", "../escape", "", "nul\x00byte"} {
		if err := AppendError(logs, session, time.Now(), "x"); err == nil {
			t.Fatalf("AppendError accepted the session name %q", session)
		}
	}
	if err := AppendError("", "cc-1", time.Now(), "x"); err == nil {
		t.Fatal("AppendError accepted an empty directory")
	}
	if _, err := os.Stat(filepath.Join(dir, "escape.log")); !os.IsNotExist(err) {
		t.Fatalf("a refused session name still wrote outside the log directory: %v", err)
	}
}

// The log stays readable and bounded: a message is cut below the reader's
// line limit, and a log past its cap is rotated aside before the next line.
func TestErrorLogStaysBounded(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 10, 16, 1, 0, 0, 0, time.UTC)
	if err := AppendError(dir, "cc-1", at, strings.Repeat("é", 70*1024)); err != nil {
		t.Fatal(err)
	}
	records, err := RecentErrors(dir, at)
	if err != nil || len(records) != 1 || len(records[0].Message) > ErrorMessageBytes {
		t.Fatalf("records=%d err=%v, want one message cut to %d bytes", len(records), err, ErrorMessageBytes)
	}
	path := filepath.Join(dir, "cc-1"+ErrorLogSuffix)
	if err := os.WriteFile(path, []byte("torn line\n"+strings.Repeat("x", ErrorLogBytes)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := AppendError(dir, "cc-1", at, "fresh"); err != nil {
		t.Fatal(err)
	}
	records, err = RecentErrors(dir, at)
	want := "herdr error log: history incomplete since 2026-10-16T01:00:00Z: " + path + ".1 holds 2 malformed line(s)"
	if err == nil || err.Error() != want || len(records) != 1 || records[0].Message != "fresh" {
		t.Fatalf("records=%+v err=%v, want the fresh record and %q", records, err, want)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("rotated log: %v, want the old log kept beside it", err)
	}
}

func TestErrorLogRetentionReportsLostErrorsAndKeepsRetainedOnes(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	lostAt := at.Add(-time.Hour)
	if err := AppendError(dir, "shared", lostAt, "old retained fault"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "shared"+ErrorLogSuffix)
	for rotation := 1; rotation <= 4; rotation++ {
		for {
			if err := AppendInfo(dir, "shared", at, strings.Repeat("i", ErrorMessageBytes)); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Size() >= ErrorLogBytes {
				break
			}
		}
		if err := AppendInfo(dir, "shared", at, "rotation"); err != nil {
			t.Fatal(err)
		}
		if err := AppendError(dir, "new-session", at, "still visible"); err != nil {
			t.Fatal(err)
		}
		records, err := RecentErrors(dir, lostAt)
		if rotation == 1 {
			if err != nil || len(records) != 2 || records[1].Session != "shared" || records[1].LogPath != path+".1" {
				t.Fatalf("first rotation: records=%+v err=%v", records, err)
			}
		} else {
			var gap *ErrorLogIncompleteError
			if !errors.As(err, &gap) || !gap.Through.Equal(lostAt) || len(records) != rotation {
				t.Fatalf(
					"rotation %d: records=%+v err=%v, want retained errors and precise loss watermark",
					rotation,
					records,
					err,
				)
			}
		}
		// A gap ending before the requested window cannot taint that window.
		if _, err := RecentErrors(dir, lostAt.Add(time.Second)); err != nil {
			t.Fatalf("rotation %d: expired gap: %v", rotation, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 { // shared.log, shared.log.1, shared.log.lost, new-session.log
		t.Fatalf("unbounded generations: %v", entries)
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > ErrorLogBytes+ErrorMessageBytes+128 {
			t.Fatalf("%s grew to %d bytes", entry.Name(), info.Size())
		}
	}
}

// Broken retained history is named, and every record still readable is kept.
func TestErrorLogNamesBrokenRotationsAndWatermarks(t *testing.T) {
	at := time.Date(2026, 10, 16, 1, 0, 0, 0, time.UTC)
	for _, test := range []struct{ suffix, cause string }{
		{".1", " holds 1 malformed line(s)"},
		{".lost", " holds a malformed retention watermark"},
	} {
		t.Run(test.suffix, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "broken.log"+test.suffix)
			if err := os.WriteFile(path, []byte("bad history\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := AppendError(dir, "fine", at, "still readable"); err != nil {
				t.Fatal(err)
			}
			records, err := RecentErrors(dir, time.Time{})
			want := "herdr error log: history incomplete since 0001-01-01T00:00:00Z: " + path + test.cause
			if err == nil || err.Error() != want || len(records) != 1 || records[0].Message != "still readable" {
				t.Fatalf("records=%+v err=%v, want the readable record and %q", records, err, want)
			}
		})
	}
	// A malformed watermark never blocks the next rotation: it is rewritten.
	dir := t.TempDir()
	path := filepath.Join(dir, "cc-1"+ErrorLogSuffix)
	if err := os.WriteFile(path+".lost", []byte("bad history\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := AppendError(dir, "cc-1", at, "rotated away"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".1"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("x", ErrorLogBytes)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := AppendError(dir, "cc-1", at, "after rotation"); err != nil {
		t.Fatalf("append over a malformed watermark: %v", err)
	}
	if through, err := readLostErrors(dir, "cc-1.log.lost"); err != nil || !through.Equal(at) {
		t.Fatalf("watermark = %s, %v, want %s", through, err, at)
	}
}

// Sessions without a Herdr pane share one log, so writers race: every line
// lands, a full log is rotated aside exactly once, and no rotation replaces
// the log another writer just rotated.
func TestErrorLogRotatesOnceUnderConcurrentWriters(t *testing.T) {
	at := time.Date(2026, 10, 16, 1, 0, 0, 0, time.UTC)
	for round := 0; round < 40; round++ {
		dir := t.TempDir()
		path := filepath.Join(dir, "shared"+ErrorLogSuffix)
		full := at.Format(time.RFC3339) + "\tkept\n" + strings.Repeat("x", ErrorLogBytes) + "\n"
		if err := os.WriteFile(path, []byte(full), 0o600); err != nil {
			t.Fatal(err)
		}
		const writers = 16
		start := make(chan struct{})
		errs := make(chan error, writers)
		var wg sync.WaitGroup
		for i := 0; i < writers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs <- AppendError(dir, "shared", at, "line")
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("round %d: AppendError under concurrent writers: %v", round, err)
			}
		}
		rotated, err := os.ReadFile(path + ".1")
		if err != nil || string(rotated) != full {
			t.Fatalf("round %d: rotated log %d bytes, err %v, want the full log kept once", round, len(rotated), err)
		}
		current, err := os.ReadFile(path)
		if want := strings.Repeat(at.Format(time.RFC3339)+"\tline\n", writers); err != nil || string(current) != want {
			t.Fatalf("round %d: current log = %q (err %v), want %q", round, current, err, want)
		}
	}
}

// A log ending in a torn fragment gets the next row on a line of its own.
func TestErrorLogAppendAfterTornTailKeepsTheRowWhole(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(dir, "cc-1"+ErrorLogSuffix)
	if err := os.WriteFile(path, []byte("2026-10-16T11:59:59Z\tpart"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := AppendError(dir, "cc-1", at, "whole row"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := "2026-10-16T11:59:59Z\tpart\n2026-10-16T12:00:00Z\twhole row\n"; string(raw) != want {
		t.Fatalf("%s = %q, want %q", path, raw, want)
	}
	got, err := RecentErrors(dir, at)
	if err != nil {
		t.Fatalf("RecentErrors(%s): %v", dir, err)
	}
	if len(got) != 1 || got[0].Message != "whole row" || !got[0].At.Equal(at) {
		t.Fatalf("RecentErrors = %+v, want the one whole row at %s", got, at)
	}
}
