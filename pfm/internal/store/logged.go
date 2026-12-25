package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/obs"
)

// storeKind names the transcript store to the db component's records.
const storeKind = "store"

// loggedDB is Store.db seen through the db door: the same three statement
// methods *sql.DB has, each writing one comp=db record (verb, table, rows,
// dur_ms) around the driver call. Every clean access path reaches the
// database through Store.logged() or an ImmediateTx, so the record is
// written exactly once per statement and the SQL text and its arguments
// stay with the driver.
type loggedDB struct {
	db *sql.DB
}

// logged is the store's *sql.DB for statements; tx.go's WithImmediateTx
// takes the raw handle for its connection.
func (s *Store) logged() loggedDB { return loggedDB{db: s.db} }

func (db loggedDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	op := obs.SQL(ctx, storeKind, query)
	result, err := db.db.ExecContext(ctx, query, args...)
	op.End(affectedRows(result, err), err)
	return result, err
}

func (db loggedDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	op := obs.SQL(ctx, storeKind, query)
	rows, err := db.db.QueryContext(ctx, query, args...)
	op.End(-1, err)
	return rows, err
}

func (db loggedDB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	op := obs.SQL(ctx, storeKind, query)
	row := db.db.QueryRowContext(ctx, query, args...)
	op.End(-1, row.Err())
	return row
}

// affectedRows reads a result's count, or -1 (unknown) when there is none
// or the driver cannot say.
func affectedRows(result sql.Result, err error) int64 {
	if err != nil || result == nil {
		return -1
	}
	affected, countErr := result.RowsAffected()
	if countErr != nil {
		return -1
	}
	return affected
}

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
	defer func() {
		if err := rows.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close rows: %w", err))
		}
	}()
	for rows.Next() {
		if err := visit(rows); err != nil {
			return fmt.Errorf("scan row: %w", err)
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if want != -1 && count != want {
		return fmt.Errorf("query returned %d rows, want %d", count, want)
	}
	return nil
}
