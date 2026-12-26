package sqlitedb_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestRestoreFromReplacesTheDatabaseUnderAnOpenConnection(t *testing.T) {
	dir := t.TempDir()
	testjail.DatabaseFiles(t, dir)
	source, target := filepath.Join(dir, "source.db"), filepath.Join(dir, "target.db")
	run(t, openStore(t, source),
		"CREATE TABLE kept (v TEXT)", "INSERT INTO kept VALUES ('before')", "PRAGMA user_version=3")
	run(t, openStore(t, target), "CREATE TABLE newer (v TEXT)", "PRAGMA user_version=4")
	destination, other := openStore(t, target), openStore(t, target)
	expect(t, other, "PRAGMA user_version", "4")
	if err := sqlitedb.RestoreFrom(context.Background(), destination, source); err != nil {
		t.Fatalf("RestoreFrom(%s from %s) = %v, want nil", target, source, err)
	}
	expect(t, other, "PRAGMA user_version", "3")
	expect(t, other, "SELECT v FROM kept", "before")
	expect(t, other, "SELECT count(*) FROM sqlite_master WHERE name = 'newer'", "0")
}
