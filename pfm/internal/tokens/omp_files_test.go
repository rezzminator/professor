package tokens

import (
	"path/filepath"
	"slices"
	"testing"
)

// A fork's calls are counted where its source counted them, so a file comes
// after every session begun before it, whatever order the directory lists.
func TestOMPFilesComeInTheOrderTheyBegan(t *testing.T) {
	root := t.TempDir()
	seedOMPUsage(t, root)
	absent := filepath.Join(t.TempDir(), "absent")
	a := &auditor{ompRoots: []string{absent, root}, since: float64(openCodeT0) - 60_000, scan: newScanState()}
	files := a.ompFiles()
	got := make([]string, len(files))
	for at, file := range files {
		got[at] = file.head.ID
		if file.sub {
			got[at] += " (sub-agent)"
		}
	}
	want := []string{"chat-one", "child (sub-agent)", "fork-one", "unpriced", "partly", "elsewhere"}
	if !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
	if a.scan.skippedOld != 1 || len(a.scan.readErrors) != 0 {
		t.Errorf("older files %d, read errors %q; want 1, none", a.scan.skippedOld, a.scan.readErrors)
	}
}
