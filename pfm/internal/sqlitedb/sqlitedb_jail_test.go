//go:build jail

package sqlitedb_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// openForeign opens path through a foreign opener and closes it when the test ends.
func openForeign(
	t *testing.T, open func(string, time.Duration) (*sql.DB, error), path string, busy time.Duration,
) *sql.DB {
	t.Helper()
	database, err := open(path, busy)
	return closing(t, path, database, err)
}

// Each open answers the same literal on SQLite's file and on the test-process
// memory database. It is a jail test: half of it is the file.
func TestMemoryModeAnswersAsTheFile(t *testing.T) {
	ctx := context.Background()
	rows := []struct {
		name string
		run  func(t *testing.T, dir string) string
		want string
	}{
		{"the row read back", func(t *testing.T, dir string) string {
			path := filepath.Join(dir, "pfm.db")
			run(t, openStore(t, path), "CREATE TABLE kept(v INTEGER); INSERT INTO kept VALUES(7)")
			return scalar(openStore(t, path), "SELECT v FROM kept")
		}, "7"},
		{"a write through a read-only handle", func(t *testing.T, dir string) string {
			path := filepath.Join(dir, "owner.db")
			run(t, openStore(t, path), "CREATE TABLE threads(id TEXT)")
			readOnly := openForeign(t, sqlitedb.OpenReadOnly, path, 2*time.Second)
			_, err := readOnly.ExecContext(ctx, "INSERT INTO threads VALUES ('a')")
			return fmt.Sprint(err)
		}, "attempt to write a readonly database (8)"},
		{"a read-only open of a missing path", func(t *testing.T, dir string) string {
			path := filepath.Join(dir, "absent.db")
			got := scalar(openForeign(t, sqlitedb.OpenReadOnly, path, 2*time.Second),
				"SELECT count(*) FROM sqlite_master")
			_, statErr := os.Stat(path)
			return fmt.Sprintf("%s; stat: %v", got, os.IsNotExist(statErr))
		}, "unable to open database file (14); stat: true"},
		// Busy is the one busy door: true for a lock refusal, wrapped or not, alone.
		{"a second writer while the first holds BEGIN IMMEDIATE", func(t *testing.T, dir string) string {
			testwait.ExactBusyTimeout(t) // this row holds the lock: the writer's busy timeout is its subject
			path := filepath.Join(dir, "busy.db")
			holder := openForeign(t, sqlitedb.OpenReadWrite, path, 50*time.Millisecond)
			run(t, holder, "CREATE TABLE rows(id TEXT)", "BEGIN IMMEDIATE")
			defer run(t, holder, "ROLLBACK")
			other := openForeign(t, sqlitedb.OpenReadWrite, path, 50*time.Millisecond)
			_, busy := other.ExecContext(ctx, "INSERT INTO rows VALUES ('refused')")
			_, missing := holder.ExecContext(ctx, "SELECT * FROM no_such_table")
			return fmt.Sprintf("%v; busy: %v, wrapped: %v, missing table: %v, plain: %v, none: %v",
				busy, sqlitedb.Busy(busy), sqlitedb.Busy(fmt.Errorf("record: %w", busy)),
				sqlitedb.Busy(missing), sqlitedb.Busy(errors.New("busy")), sqlitedb.Busy(nil))
		}, "database is locked (5) (SQLITE_BUSY); busy: true, wrapped: true, " +
			"missing table: false, plain: false, none: false"},
	}
	for _, row := range rows {
		for _, mode := range []string{"file", "memory"} {
			t.Run(row.name+" in "+mode, func(t *testing.T) {
				dir := t.TempDir()
				if mode == "file" {
					testjail.DatabaseFiles(t, dir)
				}
				if got := row.run(t, dir); got != row.want {
					t.Errorf("%s: %q, want %q", mode, got, row.want)
				}
			})
		}
	}
}

// The one pragma set every pfm store runs on, and its directory created.
func TestOpenStoreAppliesTheStorePragmaSet(t *testing.T) {
	testwait.ExactBusyTimeout(t) // the busy_timeout asked for is asserted
	dir := t.TempDir()
	testjail.DatabaseFiles(t, dir)
	database := openStore(t, filepath.Join(dir, "nested", "store.db"))
	expect(t, database, "PRAGMA journal_mode", "wal")
	expect(t, database, "PRAGMA synchronous", "1")
	expect(t, database, "PRAGMA foreign_keys", "1")
	expect(t, database, "PRAGMA busy_timeout", "10000")
}

// OpenStore's in-memory double: a new database per call, no file written.
func TestOpenStoreMemoryKeepsItsDatabaseInMemory(t *testing.T) {
	testwait.ExactBusyTimeout(t) // the busy_timeout asked for is asserted
	dir := t.TempDir()
	t.Chdir(dir)
	ctx := context.Background()
	database, name, err := sqlitedb.OpenStoreMemory(ctx)
	closing(t, name, database, err)
	expect(t, database, "PRAGMA journal_mode", "memory")
	expect(t, database, "PRAGMA foreign_keys", "1")
	expect(t, database, "PRAGMA busy_timeout", "10000")
	if got := database.Stats().MaxOpenConnections; got != 1 {
		t.Errorf("MaxOpenConnections = %d, want 1", got)
	}
	run(t, database, "CREATE TABLE kept(v INTEGER); INSERT INTO kept VALUES(7)")
	second, err := sql.Open("sqlite", name)
	expect(t, closing(t, name, second, err), "SELECT v FROM kept", "7")
	other, otherName, err := sqlitedb.OpenStoreMemory(ctx)
	closing(t, otherName, other, err)
	if otherName == name {
		t.Fatalf("two OpenStoreMemory calls share the name %s", name)
	}
	expect(t, other, "SELECT v FROM kept", "SQL logic error: no such table: kept (1)")
	for path, want := range map[string]bool{
		name:                           true,
		otherName:                      true,
		"file:/pfm-memory-0?vfs=memdb": false,
		filepath.Join(dir, "pfm.db"):   false,
	} {
		if got := sqlitedb.InMemory(path); got != want {
			t.Errorf("InMemory(%q) = %v, want %v", path, got, want)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("working directory %s holds %v (%v), want nothing", dir, entries, err)
	}
}

// Another program's store: each opener carries the caller's busy timeout and
// leaves the owner's rollback journal; ChangeStamp moves on a commit alone.
func TestForeignOpenersKeepTheOwnersSettings(t *testing.T) {
	testwait.ExactBusyTimeout(t) // the busy_timeout asked for is asserted
	dir := t.TempDir()
	testjail.DatabaseFiles(t, dir)
	path := filepath.Join(dir, "owner.db")
	owner, err := sql.Open("sqlite", path)
	must(t, "open owner", err)
	run(t, owner, "CREATE TABLE threads (id TEXT)")
	must(t, "close owner", owner.Close())
	if stamp := sqlitedb.ChangeStamp(filepath.Join(dir, "absent.db")); stamp != "" {
		t.Fatalf("ChangeStamp(absent) = %q, want none", stamp)
	}
	// A store reached through a link is stamped with the WAL beside its target.
	linked, link := filepath.Join(t.TempDir(), "linked.db"), filepath.Join(dir, "link.db")
	for _, file := range []string{linked, linked + "-wal"} {
		must(t, "write "+file, os.WriteFile(file, []byte("fixture"), 0o600))
	}
	must(t, "link", os.Symlink(linked, link))
	testjail.DatabaseFiles(t, filepath.Dir(linked))
	if got, want := sqlitedb.ChangeStamp(link), sqlitedb.ChangeStamp(linked); got == "" || got != want {
		t.Fatalf("ChangeStamp(link) = %q, want its target's %q", got, want)
	}
	unwritten := sqlitedb.ChangeStamp(path)
	readOnly := openForeign(t, sqlitedb.OpenReadOnly, path, 2*time.Second)
	expect(t, readOnly, "PRAGMA busy_timeout", "2000") // a read, which must not move the stamp
	if stamp := sqlitedb.ChangeStamp(path); unwritten == "" || stamp != unwritten {
		t.Fatalf("ChangeStamp() = %q after a read alone, want the %q before it", stamp, unwritten)
	}
	readWrite := openForeign(t, sqlitedb.OpenReadWrite, path, 5*time.Second)
	run(t, readWrite, "INSERT INTO threads VALUES ('a')")
	if stamp := sqlitedb.ChangeStamp(path); stamp == "" || stamp == unwritten {
		t.Fatalf("ChangeStamp() = %q after a commit, want another than %q", stamp, unwritten)
	}
	expect(t, readWrite, "PRAGMA busy_timeout", "5000")
	expect(t, readWrite, "PRAGMA journal_mode", "delete")
}

// A path is a path, not URI text: "?", "#" or "%41" in it must open that very
// file, never a truncated or percent-decoded neighbor read as empty.
func TestOpenersReachAPathWithURICharacters(t *testing.T) {
	dir := t.TempDir()
	testjail.DatabaseFiles(t, dir)
	path := filepath.Join(dir, "odd?dir#%41", "store.db")
	store := openStore(t, path)
	run(t, store, "CREATE TABLE marker (id TEXT)")
	must(t, "close store", store.Close())
	_, err := os.Stat(path)
	must(t, "OpenStore did not create the named file", err)
	expect(t, openForeign(t, sqlitedb.OpenReadOnly, path, time.Second), "SELECT count(*) FROM marker", "0")
	expect(t, openForeign(t, sqlitedb.OpenReadWrite, path, time.Second), "SELECT count(*) FROM marker", "0")
}
