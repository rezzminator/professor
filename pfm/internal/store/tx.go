package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// BatchSize is the maximum number of records handled by one index batch.
const BatchSize = 500

type rowQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type queryExecer interface {
	rowQueryer
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// ImmediateTx is a transaction begun with SQLite's BEGIN IMMEDIATE.
// Commit and rollback are owned by Store.WithImmediateTx; its statements are
// the store's other statement door, recorded as Store.logged's are.
type ImmediateTx struct {
	loggedDB
	conn       *sql.Conn
	statements map[string]*sql.Stmt
}

func (tx *ImmediateTx) execCachedContext(
	ctx context.Context,
	query string,
	args ...any,
) (sql.Result, error) {
	op := obs.SQL(ctx, storeKind, query)
	statement := tx.statements[query]
	if statement == nil {
		var err error
		statement, err = tx.conn.PrepareContext(ctx, query)
		if err != nil {
			op.End(-1, err)
			return nil, err
		}
		tx.statements[query] = statement
	}
	result, err := statement.ExecContext(ctx, args...)
	op.End(sqlitedb.RowsAffected(result, err), err)
	return result, err
}

func (tx *ImmediateTx) closeStatements() error {
	var closeError error
	for query, statement := range tx.statements {
		if err := statement.Close(); err != nil && closeError == nil {
			closeError = fmt.Errorf("close prepared statement %q: %w", query, err)
		}
	}
	clear(tx.statements)
	return closeError
}

func execWrite(
	ctx context.Context,
	db queryExecer,
	query string,
	args ...any,
) (sql.Result, error) {
	if tx, ok := db.(*ImmediateTx); ok {
		return tx.execCachedContext(ctx, query, args...)
	}
	return db.ExecContext(ctx, query, args...)
}

// WithImmediateTx runs fn in a BEGIN IMMEDIATE transaction.
func (s *Store) WithImmediateTx(
	ctx context.Context,
	fn func(*ImmediateTx) error,
) error {
	if fn == nil {
		return errors.New("immediate transaction callback is nil")
	}

	// One record spans the transaction: op=begin, ended with the commit's
	// result or the failure that rolled it back.
	return sqlitedb.Immediate(ctx, s.db, sqlitedb.ImmediateLabels{
		Conn:    "acquire sqlite connection",
		Lock:    "begin immediate transaction",
		Release: "rollback immediate transaction",
		Close:   "close sqlite connection",
		Record:  storeKind,
	}, func(conn *sql.Conn) (bool, error) {
		tx := &ImmediateTx{
			loggedDB:   loggedDB{DB: conn, Kind: storeKind},
			conn:       conn,
			statements: make(map[string]*sql.Stmt),
		}
		if err := fn(tx); err != nil {
			_ = tx.closeStatements()
			return false, err
		}
		if err := tx.closeStatements(); err != nil {
			return false, err
		}
		if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
			return false, fmt.Errorf("commit immediate transaction: %w", err)
		}
		return true, nil
	})
}

// Batch invokes fn for ranges of at most BatchSize records. Every range gets
// its own BEGIN IMMEDIATE transaction so a cold index does not monopolize the
// writer lock.
func (s *Store) Batch(
	ctx context.Context,
	count int,
	fn func(tx *ImmediateTx, start, end int) error,
) error {
	if count < 0 {
		return fmt.Errorf("batch record count cannot be negative: %d", count)
	}
	if fn == nil {
		return errors.New("batch callback is nil")
	}

	for start := 0; start < count; start += BatchSize {
		end := min(start+BatchSize, count)
		if err := s.WithImmediateTx(ctx, func(tx *ImmediateTx) error {
			return fn(tx, start, end)
		}); err != nil {
			return fmt.Errorf("batch records %d:%d: %w", start, end, err)
		}
	}
	return nil
}
