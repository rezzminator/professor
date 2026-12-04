package herdr

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// A torn line ages out with the record after it: it counts only while that
// record is inside the window, or when no record follows it.
func TestErrorLogTornLineCountsWhileTheRecordAfterItIsInTheWindow(t *testing.T) {
	since := time.Date(2026, 10, 16, 1, 0, 0, 0, time.UTC)
	old := since.Add(-time.Second).Format(time.RFC3339) + "\tERR\told\n"
	recent := since.Format(time.RFC3339) + "\tERR\trecent\n"
	for _, test := range []struct {
		name, rotated, current string
		unread                 string // the file named malformed, "" when the read is whole
	}{
		{"torn line before an older record", "", "torn\n" + old, ""},
		{"torn line before a record at since", "", "torn\n" + recent, "cc-1" + ErrorLogSuffix},
		{"torn line last", "", old + "torn\n", "cc-1" + ErrorLogSuffix},
		{"torn rotated tail before a recent current record", old + "torn\n", recent, "cc-1" + ErrorLogSuffix + ".1"},
		{"torn rotated tail before an older current record", old + "torn\n", old, ""},
		{"torn rotated tail, current file empty", old + "torn\n", "", "cc-1" + ErrorLogSuffix + ".1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "cc-1"+ErrorLogSuffix)
			if test.rotated != "" {
				if err := os.WriteFile(path+".1", []byte(test.rotated), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, []byte(test.current), 0o600); err != nil {
				t.Fatal(err)
			}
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
