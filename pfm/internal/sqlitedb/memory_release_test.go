package sqlitedb_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// A database whose marker's directory is removed is released at the next
// creation; one whose directory stands is still served.
func TestOpenStoreReleasesTheDatabaseOfARemovedHome(t *testing.T) {
	ctx := context.Background()
	testjail.Fleet(t)
	gone := filepath.Join(t.TempDir(), "removed-home")
	removed := filepath.Join(gone, "pfm.db")
	must(t, "ping", openStore(t, removed).PingContext(ctx))
	kept := filepath.Join(t.TempDir(), "kept.db")
	run(t, openStore(t, kept), "CREATE TABLE kept(v INTEGER); INSERT INTO kept VALUES(7)")
	orphan := readMarker(t, removed)
	aside := filepath.Join(t.TempDir(), "orphan-aside.db")
	must(t, "copy marker", os.WriteFile(aside, []byte("pfm memory database "+orphan+"\n"), 0o600))
	must(t, "remove home", os.RemoveAll(gone))
	openStore(t, filepath.Join(t.TempDir(), "next.db"))
	want := "sqlite database " + aside + " names memory database " + orphan + ", which this process no longer holds"
	if _, err := sqlitedb.OpenStore(ctx, aside); err == nil || err.Error() != want {
		t.Errorf("OpenStore(marker of a removed home) error = %v, want %q", err, want)
	}
	expect(t, openStore(t, kept), "SELECT v FROM kept", "7")
}

// markerLine is the one line the memory mode leaves at a database's path.
var markerLine = regexp.MustCompile(`^pfm memory database (file:/pfm-memory-\d+\?vfs=memdb)\n$`)

// readMarker returns the memory database name the marker at path holds.
func readMarker(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	must(t, "read marker", err)
	match := markerLine.FindStringSubmatch(string(content))
	if match == nil {
		t.Fatalf("%s holds %q, want the line %s", path, content, markerLine)
	}
	return match[1]
}
