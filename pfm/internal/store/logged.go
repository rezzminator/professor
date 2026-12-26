package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// storeKind names the transcript store to the db component's records.
const storeKind = "store"

// loggedDB is a statement surface seen through the db door (sqlitedb.Logged):
// every clean access path reaches the database through Store.logged() or an
// ImmediateTx, so the record is written exactly once per statement.
type loggedDB = sqlitedb.Logged

// logged is the store's *sql.DB for statements; tx.go's WithImmediateTx
// takes the raw handle for its connection.
func (s *Store) logged() loggedDB { return loggedDB{DB: s.db, Kind: storeKind} }

// queryLogged runs query in tx, hands each row to visit and writes its
// db.statement record with the rows it returned; want, when not -1, is the
// exact row count the query must return.
func queryLogged(
	ctx context.Context, tx *sql.Tx, query string, want int, visit func(rowScanner) error, arguments ...any,
) (returnErr error) {
	op := obs.SQL(ctx, storeKind, query)
	count := 0
	defer func() { op.End(int64(count), returnErr) }()
	rows, err := tx.QueryContext(ctx, query, arguments...)
	if err != nil {
		return err
	}
	if err := sqlitedb.Each(rows, "", "close rows", func(rows *sql.Rows) error {
		if err := visit(rows); err != nil {
			return fmt.Errorf("scan row: %w", err)
		}
		count++
		return nil
	}); err != nil {
		return err
	}
	if want != -1 && count != want {
		return fmt.Errorf("query returned %d rows, want %d", count, want)
	}
	return nil
}
