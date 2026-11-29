package sqlitedb_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestOpenStoreReleasesTheDatabaseOfARemovedHome requires a served database
// whose marker's directory is removed (t.TempDir's cleanup) to be released at
// the next creation, as ReleaseTestMemory releases a home: a copy of its
// marker then names a database this process no longer holds, while a database
// whose directory stands is still served.
func TestOpenStoreReleasesTheDatabaseOfARemovedHome(t *testing.T) {
	ctx := context.Background()
	testjail.Fleet(t)
	gone := filepath.Join(t.TempDir(), "removed-home")
	removed := filepath.Join(gone, "pfm.db")
	if err := openStore(t, removed).PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(t.TempDir(), "kept.db")
	create := "CREATE TABLE kept(v INTEGER); INSERT INTO kept VALUES(7)"
	if _, err := openStore(t, kept).ExecContext(ctx, create); err != nil {
		t.Fatal(err)
	}
	orphan := readMarker(t, removed)
	orphanAside := filepath.Join(t.TempDir(), "orphan-aside.db")
	if err := os.WriteFile(orphanAside, []byte("pfm memory database "+orphan+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	openStore(t, filepath.Join(t.TempDir(), "next.db"))
	wantOrphan := "sqlite database " + orphanAside + " names memory database " + orphan +
		", which this process no longer holds"
	if _, err := sqlitedb.OpenStore(ctx, orphanAside); err == nil || err.Error() != wantOrphan {
		t.Errorf("OpenStore(marker of a removed home) error = %v, want %q", err, wantOrphan)
	}
	var v int
	if err := openStore(t, kept).QueryRowContext(ctx, "SELECT v FROM kept").Scan(&v); err != nil || v != 7 {
		t.Errorf("OpenStore(standing home) SELECT v = %d, %v, want 7, nil", v, err)
	}
}

// markerLine is the one line the memory mode leaves at a database's path.
var markerLine = regexp.MustCompile(`^pfm memory database (file:/pfm-memory-\d+\?vfs=memdb)\n$`)

// openStore opens path through the door and closes the handle when the test ends.
func openStore(t *testing.T, path string) *sql.DB {
	t.Helper()
	database, err := sqlitedb.OpenStore(context.Background(), path)
	if err != nil {
		t.Fatalf("OpenStore(%s): %v", path, err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close %s: %v", path, err)
		}
	})
	return database
}

// readMarker returns the memory database name the marker at path holds.
func readMarker(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read marker %s: %v", path, err)
	}
	match := markerLine.FindStringSubmatch(string(content))
	if match == nil {
		t.Fatalf("%s holds %q, want the line %s", path, content, markerLine)
	}
	return match[1]
}
