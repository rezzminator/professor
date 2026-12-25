package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
)

// rowSeqSchema is ensured, never migrated (row_seq.sql).
//
//go:embed row_seq.sql
var rowSeqSchema string

// transcriptsTable is the index table of Claude's transcripts.
const transcriptsTable = "transcripts"

// countColumn defines an additive column that counts from zero.
const countColumn = "INTEGER NOT NULL DEFAULT 0"

// ensuredColumns are ensured on open rather than given a migration of their
// own, so the schema stays at 9 and an older binary, whose explicit column
// lists never name them, keeps opening the cache and leaves them alone.
// assistant_count outlived the v9 bump, which retired the cache's hidden table;
// the claude parser version bump that shipped with continued_in fills the rows
// indexed before it existed; seq belongs to row_seq.sql.
var ensuredColumns = [...]struct{ table, column, definition string }{
	{"oc_sessions", "assistant_count", countColumn},
	{transcriptsTable, "continued_in", "TEXT NOT NULL DEFAULT ''"},
	{transcriptsTable, "seq", countColumn},
	{"rollouts", "seq", countColumn},
}

// ensuredSchemaMeta holds the ensuredSchema this cache already has, so an open
// that has nothing to ensure takes no write lock.
const ensuredSchemaMeta = "ensured_schema"

// ensuredSchema fingerprints what ensureSchema ensures.
var ensuredSchema = fmt.Sprintf("%x", sha256.Sum256(fmt.Append(nil, ensuredColumns, rowSeqSchema)))

// ensureSchema ensures the additive columns and the index tables' write count.
func ensureSchema(ctx context.Context, tx *ImmediateTx) error {
	for _, ensured := range ensuredColumns {
		if err := ensureColumn(ctx, tx, ensured.table, ensured.column, ensured.definition); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, rowSeqSchema); err != nil {
		return fmt.Errorf("ensure the index write count: %w", err)
	}
	return tx.SetMeta(ctx, ensuredSchemaMeta, ensuredSchema)
}

// ensureColumn adds one additive column when the table lacks it. table,
// column and definition are compile-time constants, never user input.
func ensureColumn(ctx context.Context, tx *ImmediateTx, table, column, definition string) error {
	rows, err := tx.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return fmt.Errorf("inspect %s columns: %w", table, err)
	}
	present := false
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			return errors.Join(fmt.Errorf("scan %s column: %w", table, err), rows.Close())
		}
		if name == column {
			present = true
		}
	}
	if err := rows.Err(); err != nil {
		return errors.Join(fmt.Errorf("iterate %s columns: %w", table, err), rows.Close())
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close %s columns: %w", table, err)
	}
	if present {
		return nil
	}
	if _, err := tx.ExecContext(
		ctx,
		"ALTER TABLE "+table+" ADD COLUMN "+column+" "+definition,
	); err != nil {
		return fmt.Errorf("ensure %s.%s: %w", table, column, err)
	}
	return nil
}
