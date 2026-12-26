package fleetdb

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// The reader must not be what creates the state store: a missing database is a
// missing database, not an empty one.
func TestPrimaryAccountNeverCreatesTheDatabase(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	values := paths.Values{
		StateDB: filepath.Join(root, "state", "pfm.db"),
		Home:    filepath.Join(root, "home"),
	}
	wantPrimary(t, values, 0, false)
	wantNoFile(t, values.StateDB)
}

func TestSetPrimaryAccountKeepsDatabaseAndMirrorInLockstep(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	values := paths.Values{
		Home:    root,
		StateDB: filepath.Join(root, ".local", "state", "pfm", "pfm.db"),
	}
	must(t, SetClaudePrimaryAccount(context.Background(), values, 2, 123))
	wantPrimary(t, values, 2, true)
	content, err := os.ReadFile(filepath.Join(root, ".claude-primary"))
	must(t, err)
	if string(content) != "2\n" {
		t.Fatalf("mirror=%q, want 2\\n", content)
	}
}

// A database another pfm is still creating holds no primary account yet:
// every state its creation passes through reads as nothing set, never as an
// error, and the finished database with a primary set returns it.
func TestClaudePrimaryAccountReadsADatabaseBeingCreatedAsNothingSet(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		create  func(t *testing.T, values paths.Values)
		account int
		found   bool
	}{
		{name: "file made, no table yet", create: databaseAt("")},
		{
			name:   "tables made, meta not yet",
			create: databaseAt("CREATE TABLE hidden(uuid TEXT PRIMARY KEY, hidden_at INTEGER NOT NULL)"),
		},
		{name: "schema made, migrations pending", create: databaseAt(schemaDDL)},
		{
			name: "creation finished, primary set",
			create: func(t *testing.T, values paths.Values) {
				t.Helper()
				state := openState(t, values.StateDB)
				must(t, state.SetMeta(context.Background(), PrimaryAccountKey, "3", 99))
				must(t, state.Close())
			},
			account: 3,
			found:   true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			values := paths.Values{StateDB: filepath.Join(root, "state", "pfm.db"), Home: filepath.Join(root, "home")}
			tc.create(t, values)
			wantPrimary(t, values, tc.account, tc.found)
		})
	}
}

// wantPrimary fails unless the primary account read from values is exactly this, with no error.
func wantPrimary(t *testing.T, values paths.Values, account int, found bool) {
	t.Helper()
	got, ok, err := ClaudePrimaryAccount(context.Background(), values)
	if got != account || ok != found || err != nil {
		t.Fatalf(
			"ClaudePrimaryAccount(%s) = %d, %v, %v; want %d, %v, nil",
			values.StateDB,
			got,
			ok,
			err,
			account,
			found,
		)
	}
}

// databaseAt leaves a state database where a creation that has run ddl stops:
// opened as every pfm opens it, user_version still 0.
func databaseAt(ddl string) func(t *testing.T, values paths.Values) {
	return func(t *testing.T, values paths.Values) {
		t.Helper()
		db, err := sqlitedb.OpenStore(context.Background(), values.StateDB)
		must(t, err)
		_, err = db.Exec(ddl)
		must(t, err)
		must(t, db.Close())
	}
}
