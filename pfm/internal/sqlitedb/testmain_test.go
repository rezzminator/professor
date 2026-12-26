package sqlitedb_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestMain(m *testing.M) { os.Exit(testjail.Run(m)) }

// openStore opens path through the door and closes the handle when the test ends.
func openStore(t *testing.T, path string) *sql.DB {
	t.Helper()
	database, err := sqlitedb.OpenStore(context.Background(), path)
	return closing(t, path, database, err)
}

// closing fails on an open's error and closes the handle when the test ends.
func closing(t *testing.T, path string, database *sql.DB, err error) *sql.DB {
	t.Helper()
	must(t, "open "+path, err)
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close %s: %v", path, err)
		}
	})
	return database
}

func must(t *testing.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

func run(t *testing.T, database *sql.DB, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		_, err := database.ExecContext(context.Background(), statement)
		must(t, statement, err)
	}
}

// scalar is the one value query answers, printed; a failed query is its error.
func scalar(database *sql.DB, query string) string {
	var value any
	if err := database.QueryRowContext(context.Background(), query).Scan(&value); err != nil {
		return err.Error()
	}
	return fmt.Sprint(value)
}

func expect(t *testing.T, database *sql.DB, query, want string) {
	t.Helper()
	if got := scalar(database, query); got != want {
		t.Errorf("%s = %q, want %q", query, got, want)
	}
}
