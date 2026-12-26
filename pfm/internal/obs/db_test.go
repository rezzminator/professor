package obs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

// One comp=db record per statement and per open: its shape, never the SQL text
// or a literal in it; unknown rows and zero retries are omitted.
func TestSQLRecordsShapeNeverText(t *testing.T) {
	ctx, recorder := Test(t)
	op := SQL(ctx, "fleet", "INSERT INTO hidden(uuid,hidden_at) VALUES(?, 'sk-PLANTED-literal') "+
		"ON CONFLICT(uuid) DO UPDATE SET hidden_at=excluded.hidden_at")
	op.Retries = 2
	op.End(1, nil)
	SQL(ctx, "store", "SELECT 1 FROM transcripts").End(-1, errors.New("database is locked"))
	SQLOpen(ctx, "store", "/home/x/.pfm/pfm.db")(nil)
	SQLOpen(ctx, "readonly", "/state.sqlite")(errors.New("unable to open"))

	held := records(t, recorder, 4)
	wantRecord(t, held[0], "db.statement", slog.LevelInfo, fields{
		FieldComp: "db", "op": "insert", "table": "hidden", "kind": "fleet",
		"rows": float64(1), "retries": float64(2), FieldDur: logged,
	})
	wantRecord(t, held[1], "db.statement", slog.LevelError,
		fields{"rows": nil, "retries": nil, FieldErr: "database is locked"})
	wantFields(t, held[2], fields{FieldComp: "db", "kind": "store", "path": "/home/x/.pfm/pfm.db", FieldDur: logged})
	if held[2].Message != "db.open" {
		t.Fatalf("record = %s, want db.open", held[2].Message)
	}
	wantRecord(t, held[3], "db.open", slog.LevelError, nil)
	noSecrets(t, recorder.Raw(), "PLANTED", "VALUES", "excluded")
}

// The verb/table reading for the statement shapes the access layers write.
func TestSQLShapeOfEveryStatementKind(t *testing.T) {
	for _, row := range []struct{ query, op, table string }{
		{"SELECT value FROM meta WHERE key=?", "select", "meta"},
		{"\n\tSELECT t.uuid, t.name\n\tFROM transcripts t LEFT JOIN hidden h ON h.uuid=t.uuid", "select", "transcripts"},
		{"DELETE FROM transcripts WHERE uuid=?", "delete", "transcripts"},
		{"UPDATE meta SET val=? WHERE key=?", "update", "meta"},
		{"INSERT OR IGNORE INTO cx_names(id) VALUES(?)", "insert", "cx_names"},
		{"CREATE TABLE IF NOT EXISTS issues (id INTEGER)", "create", "issues"},
		{"CREATE INDEX IF NOT EXISTS issues_status ON issues(status)", "create", "issues"},
		{"PRAGMA journal_mode=WAL", "pragma", "journal_mode"},
		{"PRAGMA table_info(threads)", "pragma", "table_info"},
		{"BEGIN IMMEDIATE", "begin", ""},
		{"COMMIT", "commit", ""},
		{"WITH recent AS (SELECT id FROM rollouts) SELECT * FROM recent", "with", "rollouts"},
		{"", "", ""},
	} {
		if op, table := statementShape(row.query); op != row.op || table != row.table {
			t.Errorf("%q -> %s %s, want %s %s", row.query, op, table, row.op, row.table)
		}
	}
}

// A fast first-try success is DEBUG (it was ~half of every log line); a
// failure, a retry and a SlowCall stay visible.
func TestDatabaseRecordsLevelByOutcome(t *testing.T) {
	for _, row := range []struct {
		name    string
		elapsed time.Duration
		retries int
		err     error
		want    slog.Level // db.statement
		open    slog.Level // db.open: an open has no retry count
	}{
		{"fast success", 3 * time.Millisecond, 0, nil, slog.LevelDebug, slog.LevelDebug},
		{"slow success", SlowCall, 0, nil, slog.LevelInfo, slog.LevelInfo},
		{"retried success", time.Millisecond, 1, nil, slog.LevelInfo, slog.LevelDebug},
		{"failure", time.Millisecond, 0, errors.New("database is locked"), slog.LevelError, slog.LevelError},
		// A picker the user dismissed cancels its query: the caller ended it on purpose.
		{
			"cancelled by its caller", time.Millisecond, 0, fmt.Errorf("query comms: %w", context.Canceled),
			slog.LevelInfo, slog.LevelInfo,
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			fake := clock.NewFake(time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC))
			ctx, recorder := Test(t, WithTestClock(fake))
			statement := SQL(ctx, "fleet", "SELECT value FROM meta WHERE key=?")
			statement.Retries = row.retries
			fake.Advance(row.elapsed)
			statement.End(1, row.err)
			finish := SQLOpen(ctx, "store", "/state/pfm.db")
			fake.Advance(row.elapsed)
			finish(row.err)
			held := records(t, recorder, 2)
			wantRecord(t, held[0], "db.statement", row.want, nil)
			wantRecord(t, held[1], "db.open", row.open, nil)
		})
	}
}
