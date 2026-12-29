package doctor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestSameExecutableComparesBytesOnlyBetweenEqualSizes covers each answer sameExecutable can give.
func TestSameExecutableComparesBytesOnlyBetweenEqualSizes(t *testing.T) {
	root := t.TempDir()
	canonical := filepath.Join(root, "canonical")
	must(t, testjail.WriteExecutableNeverRun(canonical, []byte("abc"), 0o700))
	for name, body := range map[string]string{"equal": "abc", "other bytes": "abd", "longer": "abcd", "empty": ""} {
		must(t, testjail.WriteExecutableNeverRun(filepath.Join(root, name), []byte(body), 0o700))
	}
	must(t, os.Symlink(canonical, filepath.Join(root, "link")))
	info, err := readableInfo(canonical)
	must(t, err)
	for name, want := range map[string]bool{
		"equal": true, "link": true, "other bytes": false, "longer": false, "empty": false,
	} {
		if got, err := sameExecutable(filepath.Join(root, name), canonical, info); err != nil || got != want {
			t.Errorf("sameExecutable(%s) = %t, %v; want %t", name, got, err, want)
		}
	}
	if _, err := sameExecutable(filepath.Join(root, "missing"), canonical, info); !os.IsNotExist(err) {
		t.Errorf("sameExecutable(missing) error = %v, want not exist", err)
	}
}
