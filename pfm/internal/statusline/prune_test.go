package statusline

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestScanCheckpointsOutlivingTheirAgeArePruned: a render's scans remove the
// checkpoints (and a killed render's scratch files) not written for a day, and
// keep the rest.
func TestScanCheckpointsOutlivingTheirAgeArePruned(t *testing.T) {
	cache := t.TempDir()
	dir := filepath.Join(cache, scanCheckpointDir+"-"+strconv.Itoa(os.Getuid()))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	stale, scratch, fresh := filepath.Join(dir, "spend-old.json"), filepath.Join(dir, ".spend-x.json.tmp-1"),
		filepath.Join(dir, "spend-new.json")
	for _, file := range []string{stale, scratch, fresh} {
		if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-25 * time.Hour)
	for _, file := range []string{stale, scratch} {
		if err := os.Chtimes(file, old, old); err != nil {
			t.Fatal(err)
		}
	}
	var warn strings.Builder
	newTranscriptScans(cache, &warn)
	for file, want := range map[string]bool{stale: false, scratch: false, fresh: true} {
		if _, err := os.Stat(file); (err == nil) != want {
			t.Fatalf("%s present %v; want %v (warnings %q)", file, err == nil, want, warn.String())
		}
	}
}

// TestScanCheckpointPruneCapsTheTotalAndWaitsItsTurn: past the byte cap the
// oldest checkpoints go first until the rest fit; a prune within the hour of
// the last does nothing.
func TestScanCheckpointPruneCapsTheTotalAndWaitsItsTurn(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	for index, name := range []string{"a.json", "b.json", "c.json"} {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(strings.Repeat("x", 100)), 0o600); err != nil {
			t.Fatal(err)
		}
		written := now.Add(time.Duration(index-3) * time.Minute) // a oldest, c newest
		if err := os.Chtimes(file, written, written); err != nil {
			t.Fatal(err)
		}
	}
	var warn strings.Builder
	pruneStaleFiles(dir, now, time.Hour, 150, &warn)
	for name, want := range map[string]bool{"a.json": false, "b.json": false, "c.json": true} {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != want {
			t.Fatalf("%s present %v; want %v (warnings %q)", name, err == nil, want, warn.String())
		}
	}
	pruneStaleFiles(dir, now.Add(30*time.Minute), time.Hour, 0, &warn)
	if _, err := os.Stat(filepath.Join(dir, "c.json")); err != nil || warn.Len() != 0 {
		t.Fatalf("second prune within the hour: c.json %v, warnings %q; want it kept, none", err, warn.String())
	}
}
