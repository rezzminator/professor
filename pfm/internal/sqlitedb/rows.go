package sqlitedb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// Rows is what a row loop reads; *sql.Rows is one.
type Rows interface {
	Next() bool
	Scan(...any) error
	Err() error
	Close() error
}

// Each hands every row of rows to visit and closes rows. An error of visit ends
// the read and is returned as it is. A failed iteration is returned after the
// label iterate, a failed close is joined to whatever else went wrong after the
// label closing; an empty label leaves the cause bare.
func Each[R Rows](rows R, iterate, closing string, visit func(R) error) (returnErr error) {
	defer func() {
		if err := rows.Close(); err != nil {
			returnErr = errors.Join(returnErr, labeled(closing, err))
		}
	}()
	for rows.Next() {
		if err := visit(rows); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return labeled(iterate, err)
	}
	return nil
}

func labeled(label string, err error) error {
	if label == "" {
		return err
	}
	return fmt.Errorf("%s: %w", label, err)
}

// Statements is the statement surface *sql.DB, *sql.Conn and *sql.Tx share.
type Statements interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Logged is DB seen through the db door: each statement writes one comp=db
// record (verb, table, rows, dur_ms) under Kind around the driver call. The SQL
// text and its arguments stay with the driver: obs.SQL reads the shape alone.
type Logged struct {
	DB   Statements
	Kind string
}

// ExecContext runs a statement and records the rows it affected.
func (db Logged) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	op := obs.SQL(ctx, db.Kind, query)
	result, err := db.DB.ExecContext(ctx, query, args...)
	op.End(RowsAffected(result, err), err)
	return result, err
}

// QueryContext runs a query and records it.
func (db Logged) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	op := obs.SQL(ctx, db.Kind, query)
	rows, err := db.DB.QueryContext(ctx, query, args...)
	op.End(-1, err)
	return rows, err
}

// QueryRowContext runs a one-row query and records it.
func (db Logged) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	op := obs.SQL(ctx, db.Kind, query)
	row := db.DB.QueryRowContext(ctx, query, args...)
	op.End(-1, row.Err())
	return row
}

// RowsAffected reads a result's count, or -1 (unknown) when there is none or
// the driver cannot say.
func RowsAffected(result sql.Result, err error) int64 {
	if err != nil || result == nil {
		return -1
	}
	affected, countErr := result.RowsAffected()
	if countErr != nil {
		return -1
	}
	return affected
}

// rollbackTimeout bounds the rollback of an immediate transaction, which runs
// even when the caller's context is already cancelled.
const rollbackTimeout = time.Second

// ImmediateLabels name a caller's work in the errors Immediate itself returns.
type ImmediateLabels struct {
	Conn, Lock, Release string
	// Close labels a failed connection close; empty leaves the cause bare.
	Close string
	// Record, when set, is the db kind under which one record spans the
	// transaction: begun at BEGIN IMMEDIATE, ended with the returned error.
	Record string
}

// Immediate runs fn on one connection inside a BEGIN IMMEDIATE transaction. The
// write lock is taken up front, through the busy handler: a deferred
// transaction whose first statement only reads fails SQLITE_BUSY at once when
// it upgrades after another connection wrote. fn commits and reports committed;
// a transaction it leaves open is rolled back.
func Immediate(
	ctx context.Context,
	db *sql.DB,
	labels ImmediateLabels,
	fn func(*sql.Conn) (committed bool, err error),
) (returnErr error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("%s: %w", labels.Conn, err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			returnErr = errors.Join(returnErr, labeled(labels.Close, err))
		}
	}()
	end := func(error) {}
	if labels.Record != "" {
		op := obs.SQL(ctx, labels.Record, "BEGIN IMMEDIATE")
		end = func(err error) { op.End(-1, err) }
	}
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		end(err)
		return fmt.Errorf("%s: %w", labels.Lock, err)
	}
	committed := false
	defer func() {
		if !committed {
			rollbackCtx, cancel := context.WithTimeout(context.Background(), clock.Bound(rollbackTimeout))
			defer cancel()
			if _, err := conn.ExecContext(rollbackCtx, "ROLLBACK"); err != nil {
				returnErr = errors.Join(returnErr, fmt.Errorf("%s: %w", labels.Release, err))
			}
		}
		end(returnErr)
	}()
	committed, returnErr = fn(conn)
	return returnErr
}
