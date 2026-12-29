package sqlitedb

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
)

// fakeRows yields values, then reports iterate from Err and closing from Close.
type fakeRows struct {
	values           []string
	next             int
	iterate, closing error
	closed           bool
}

func (rows *fakeRows) Next() bool { rows.next++; return rows.next <= len(rows.values) }

func (rows *fakeRows) Scan(dest ...any) error {
	*dest[0].(*string) = rows.values[rows.next-1]
	return nil
}

func (rows *fakeRows) Err() error   { return rows.iterate }
func (rows *fakeRows) Close() error { rows.closed = true; return rows.closing }

// No failure of a read is swallowed: each keeps its cause, under its label.
func TestEachReportsEveryFailureUnderItsLabel(t *testing.T) {
	visit, iterate, closing := errors.New("bad row"), errors.New("cut"), errors.New("stuck")
	for _, test := range []struct {
		name                       string
		visit, iterate, closing    error
		iterateLabel, closingLabel string
		seen                       []string
		want                       string
	}{
		{name: "a clean read", iterateLabel: "iterate", closingLabel: "close", seen: []string{"a", "b"}},
		{name: "visit ends the read", visit: visit, seen: []string{"a"}, want: "bad row"},
		{name: "iteration", iterate: iterate, iterateLabel: "iterate", seen: []string{"a", "b"}, want: "iterate: cut"},
		{name: "close", closing: closing, closingLabel: "close", seen: []string{"a", "b"}, want: "close: stuck"},
		{name: "bare labels", iterate: iterate, closing: closing, seen: []string{"a", "b"}, want: "cut\nstuck"},
		{name: "visit and close", visit: visit, closing: closing, closingLabel: "close", seen: []string{"a"}, want: "bad row\nclose: stuck"},
	} {
		t.Run(test.name, func(t *testing.T) {
			rows := &fakeRows{values: []string{"a", "b"}, iterate: test.iterate, closing: test.closing}
			var seen []string
			err := Each(rows, test.iterateLabel, test.closingLabel, func(rows *fakeRows) error {
				var value string
				if err := rows.Scan(&value); err != nil {
					return err
				}
				seen = append(seen, value)
				return test.visit
			})
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != test.want || !slices.Equal(seen, test.seen) || !rows.closed {
				t.Fatalf("Each() = %q, seen %q, closed %v; want %q, %q", got, seen, rows.closed, test.want, test.seen)
			}
			for _, cause := range []error{test.visit, test.iterate, test.closing} {
				if cause != nil && !errors.Is(err, cause) {
					t.Fatalf("Each() = %v lost its cause %v", err, cause)
				}
			}
		})
	}
}

// A transaction fn leaves open is rolled back; the connection is free again.
func TestImmediateRollsBackWhatFnDidNotCommit(t *testing.T) {
	ctx := context.Background()
	db, _, err := OpenStoreMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	refused := errors.New("refused")
	err = Immediate(ctx, db, ImmediateLabels{}, func(conn *sql.Conn) (bool, error) {
		if _, err := conn.ExecContext(ctx, "CREATE TABLE t(v)"); err != nil {
			t.Fatal(err)
		}
		return false, refused
	})
	if err == nil || err.Error() != "refused" {
		t.Fatalf("Immediate() = %v, want refused", err)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master").Scan(&count); err != nil || count != 0 {
		t.Fatalf("tables after rollback = %d, %v; want 0", count, err)
	}
}
