package herdr

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// A torn line counts only while the record after it is inside the window, or none follows it.
func TestErrorLogTornLineCountsWhileTheRecordAfterItIsInTheWindow(t *testing.T) {
	since := time.Date(2026, 10, 16, 1, 0, 0, 0, time.UTC)
	old := since.Add(-time.Second).Format(time.RFC3339) + "\tERR\told\n"
	recent := since.Format(time.RFC3339) + "\tERR\trecent\n"
	for _, test := range []struct {
		name, rotated, current string
		unread                 string        // the file named malformed, "" when the read is whole
		rotatedAge             time.Duration // the rotated file's mtime relative to since
	}{
		{"torn line before an older record", "", "torn\n" + old, "", 0},
		{"torn line before a record at since", "", "torn\n" + recent, "cc-1" + ErrorLogSuffix, 0},
		{"torn line last", "", old + "torn\n", "cc-1" + ErrorLogSuffix, 0},
		{"torn rotated tail before a recent current record", old + "torn\n", recent, "cc-1" + ErrorLogSuffix + ".1", 0},
		{"torn rotated tail before an older current record", old + "torn\n", old, "", 0},
		{"torn rotated tail, current empty, rotated written before since", old + "torn\n", "", "", -time.Second},
		{"torn rotated tail, current empty, rotated written at since", old + "torn\n", "", "cc-1" + ErrorLogSuffix + ".1", 0},
		{"torn rotated tail, current empty, rotated written after since", old + "torn\n", "", "cc-1" + ErrorLogSuffix + ".1", time.Second},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "cc-1"+ErrorLogSuffix)
			if test.rotated != "" {
				must(t, os.WriteFile(path+".1", []byte(test.rotated), 0o600))
				mtime := since.Add(test.rotatedAge)
				must(t, os.Chtimes(path+".1", mtime, mtime))
			}
			must(t, os.WriteFile(path, []byte(test.current), 0o600))
			_, err := RecentErrors(dir, since)
			var want []string
			if test.unread != "" {
				want = []string{filepath.Join(dir, test.unread) + " holds 1 malformed line(s)"}
			}
			var got []string
			var gap *ErrorLogIncompleteError
			if errors.As(err, &gap) {
				got = gap.Unread
			} else if err != nil {
				t.Fatalf("RecentErrors(%s): %v", dir, err)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("unread = %q, want %q (dir %s)", got, want, dir)
			}
		})
	}
}

// A torn tail of the current log counts only while the file was last written at or after since.
func TestErrorLogCurrentTornTailAgesOutWithTheFile(t *testing.T) {
	since := time.Date(2026, 10, 16, 1, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name   string
		mtime  time.Time
		unread bool
	}{
		{"written before since", since.Add(-time.Second), false},
		{"written at since", since, true},
		{"written after since", since.Add(time.Second), true},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "cc-1"+ErrorLogSuffix)
			old := since.Add(-time.Hour).Format(time.RFC3339) + "\tERR\told\n"
			must(t, os.WriteFile(path, []byte(old+"torn\n"), 0o600))
			must(t, os.Chtimes(path, test.mtime, test.mtime))
			_, err := RecentErrors(dir, since)
			var gap *ErrorLogIncompleteError
			var got []string
			if errors.As(err, &gap) {
				got = gap.Unread
			} else if err != nil {
				t.Fatalf("RecentErrors(%s): %v", dir, err)
			}
			var want []string
			if test.unread {
				want = []string{path + " holds 1 malformed line(s)"}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("unread = %q, want %q (dir %s)", got, want, dir)
			}
		})
	}
}
