//go:build jail

package sqlitedb_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// The test-process memory mode: one database per path, kept until its home is
// released; what the door did not write is refused by name.
func TestOpenStoreServesAPathFromMemoryInATestProcess(t *testing.T) {
	ctx := context.Background()
	root := testjail.Fleet(t)
	path := filepath.Join(root, "home", ".local", "state", "pfm", "pfm.db")
	first, second := openStore(t, path), openStore(t, path)
	run(t, first, "CREATE TABLE kept(v INTEGER); INSERT INTO kept VALUES(7)")
	expect(t, second, "SELECT v FROM kept", "7")
	expect(t, second, "PRAGMA journal_mode", "memory")
	name := readMarker(t, path)
	attach := func(path, want string) {
		t.Helper()
		if got, err := sqlitedb.AttachName(path); err != nil || got != want {
			t.Errorf("AttachName(%s) = %q, %v; want %q", path, got, err, want)
		}
	}
	attach(path, name)
	absent := filepath.Join(root, "index-absent.db")
	created, err := sqlitedb.AttachName(absent) // ATTACH creates a missing file
	if want := readMarker(t, absent); err != nil || created != want || created == name {
		t.Errorf("AttachName(%s) = %q, %v; want a new database %q", absent, created, err, want)
	}
	memory, memoryName, err := sqlitedb.OpenStoreMemory(ctx)
	closing(t, memoryName, memory, err)
	attach(memoryName, memoryName)
	for _, database := range []*sql.DB{first, second} {
		must(t, "close", database.Close())
	}
	expect(t, openStore(t, path), "SELECT v FROM kept", "7")

	aside := filepath.Join(t.TempDir(), "aside.db")
	var released string
	t.Run("a home of its own", func(t *testing.T) {
		inner := filepath.Join(testjail.Fleet(t), "pfm.db")
		openStore(t, inner)
		released = readMarker(t, inner)
		content, err := os.ReadFile(inner)
		must(t, "read marker", err)
		must(t, "copy marker", os.WriteFile(aside, content, 0o600))
	})
	refused := func(what, path, want string) {
		t.Helper()
		if _, err := sqlitedb.OpenStore(ctx, path); err == nil || err.Error() != want {
			t.Errorf("OpenStore(%s) error = %v, want %q", what, err, want)
		}
	}
	gone := "sqlite database " + aside + " names memory database " + released + ", which this process no longer holds"
	refused("copied marker", aside, gone)
	if _, err := sqlitedb.AttachName(aside); err == nil || err.Error() != gone {
		t.Errorf("AttachName(copied marker) error = %v, want %q", err, gone)
	}

	dir := t.TempDir()
	foreign := filepath.Join(dir, "pfm.db")
	must(t, "write foreign", os.WriteFile(foreign, []byte("not a database"), 0o600))
	refused("a file the door did not write", foreign, "sqlite database "+foreign+
		" is a file this test process did not write; a test that needs SQLite's own file calls testjail.DatabaseFiles")

	raced := filepath.Join(dir, "raced.db")
	var opens sync.WaitGroup
	for writer := range 8 {
		opens.Go(func() {
			database, err := sqlitedb.OpenStore(ctx, raced)
			if err == nil {
				_, err = database.ExecContext(ctx,
					"CREATE TABLE IF NOT EXISTS w(v INTEGER); INSERT INTO w VALUES(?)", writer)
				err = errors.Join(err, database.Close())
			}
			if err != nil {
				t.Errorf("writer %d on %s: %v", writer, raced, err)
			}
		})
	}
	opens.Wait()
	expect(t, openStore(t, raced), "SELECT count(*) FROM w", "8") // eight first opens, one database

	empty := filepath.Join(dir, "empty.db")
	must(t, "write empty", os.WriteFile(empty, nil, 0o600))
	expect(t, openStore(t, empty), "PRAGMA journal_mode", "memory") // an empty file is a new database
	readMarker(t, empty)
}
