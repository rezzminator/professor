package fleetdb

import (
	"context"
	"database/sql"

	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// kind names this database to the db component's records.
const kind = "fleet"

// logged is the store's *sql.DB seen through the db door.
func (s *Store) logged() sqlitedb.Logged { return sqlitedb.Logged{DB: s.db, Kind: kind} }

// exec, query and queryRow are the only way a Store operation reaches its
// *sql.DB, each through logged.
func (s *Store) exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return s.logged().ExecContext(ctx, query, args...)
}

func (s *Store) query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return s.logged().QueryContext(ctx, query, args...)
}

func (s *Store) queryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return s.logged().QueryRowContext(ctx, query, args...)
}

// skipRow reports one stored row a list read could not decode. The read keeps
// every other row: one bad row costs itself, never the list it sits in.
func skipRow(ctx context.Context, table string, err error) {
	obs.Logger(ctx).Warn("fleet.row.skipped", "table", table, obs.FieldErr, err.Error())
}
