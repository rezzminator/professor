package fleetdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func TestMain(m *testing.M) { os.Exit(testjail.Run(m)) }

// must ends the test on an error no case expects.
func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// closeAndReport closes what a test opened; a failed close fails it.
func closeAndReport(t testing.TB, closer io.Closer) {
	t.Helper()
	if err := closer.Close(); err != nil {
		t.Error(err)
	}
}

// expect takes a call's (value, error) and fails unless the error is nil and the value is want.
func expect[T any](t testing.TB, label string, want T) func(T, error) {
	t.Helper()
	return func(got T, err error) {
		t.Helper()
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s = %#v, %v; want %#v", label, got, err, want)
		}
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// processClock puts a fake on the process clock. The backup before a migration
// bounds its WAL checkpoint there: on a fake, that bound arms no real timer.
func processClock(t *testing.T) *clock.Fake {
	t.Helper()
	fake := clock.NewFake(time.Unix(1_800_000_000, 0))
	testwait.ProcessClock(t, fake)
	return fake
}

// openState opens the shared state file at path, healthy, closed with the test.
func openState(t *testing.T, path string) *Store {
	t.Helper()
	state := OpenSharedState(context.Background(), paths.Values{StateDB: path})
	must(t, state.Degraded())
	t.Cleanup(func() { _ = state.Close() })
	return state
}

// unusableStateDB is a database path under a plain file, which nothing can open.
func unusableStateDB(t *testing.T) string {
	t.Helper()
	blocker := filepath.Join(t.TempDir(), "blocker")
	must(t, os.WriteFile(blocker, []byte("x"), 0o600))
	return filepath.Join(blocker, "pfm.db")
}

func run(t *testing.T, state *Store, statement string, args ...any) {
	t.Helper()
	if _, err := state.db.ExecContext(context.Background(), statement, args...); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

// scalar is the one value query returns, as text.
func scalar(t *testing.T, db interface {
	QueryRow(string, ...any) *sql.Row
}, query string,
) string {
	t.Helper()
	var value any
	if err := db.QueryRow(query).Scan(&value); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return fmt.Sprint(value)
}

// wantScalar fails unless query returns the one value want, printed.
func wantScalar(t *testing.T, db interface {
	QueryRow(string, ...any) *sql.Row
}, query string, want any,
) {
	t.Helper()
	if got := scalar(t, db, query); got != fmt.Sprint(want) {
		t.Fatalf("%s = %s, want %v", query, got, want)
	}
}

func wantNoFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat %s = %v, want no such file", path, err)
	}
}

func wantColumns(t *testing.T, state *Store, table string, want ...string) {
	t.Helper()
	got := queryColumn(t, state, "SELECT name FROM pragma_table_info('"+table+"') ORDER BY cid")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s columns = %q, want %q", table, got, want)
	}
}

// seedSharedState writes a database file the way an older pfm left it.
func seedSharedState(t *testing.T, path, script string) {
	t.Helper()
	db, err := sqlitedb.OpenReadWrite(path, time.Second)
	must(t, err)
	_, err = db.Exec(script)
	must(t, errors.Join(err, db.Close()))
}
