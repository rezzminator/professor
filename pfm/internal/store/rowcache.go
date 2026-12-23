package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/rezzminator/professor/pfm/internal/obs"
)

// rowCache is one index table (transcripts or rollouts) as this Store last
// read it. Every write to either table moves row_seq and stamps the written
// row's seq (row_seq.sql), so a repeated read asks only for the rows
// written since the last one, and an unchanged row_seq asks for nothing more:
// a long-lived reader (the Herdr indicator painter's held Store) rereads what
// changed instead of the whole table each scan, and a new process starts from
// the rows an earlier one saved (rowsnapshot.go).
type rowCache[T any] struct {
	mu      sync.Mutex
	table   string
	key     string
	columns string
	id      func(*T) string
	fields  func(*T) []any
	// database is the cache database's path, which the snapshot sits beside.
	database string

	loaded bool
	seq    int64
	// sorted is the table's rows ordered by key.
	sorted []T
	// unsaved counts the rows read from the table since the saved snapshot.
	unsaved int
}

func newTranscriptCache(database string) *rowCache[Transcript] {
	return &rowCache[Transcript]{
		table: "transcripts", key: "uuid", columns: transcriptColumns, database: database,
		id: func(row *Transcript) string { return row.UUID }, fields: transcriptFields,
	}
}

func newRolloutCache(database string) *rowCache[Rollout] {
	return &rowCache[Rollout]{
		table: "rollouts", key: "id", columns: rolloutColumns, database: database,
		id: func(row *Rollout) string { return row.ID }, fields: rolloutFields,
	}
}

// Transcripts returns all transcripts ordered by UUID.
func (s *Store) Transcripts(ctx context.Context) ([]Transcript, error) {
	var transcripts []Transcript
	var err error
	if s.readOnly || s.transcripts == nil {
		// A read-only open never migrates, so it may predate row_seq; a Store
		// opened without WithRowCache reads whole and keeps nothing.
		transcripts, err = queryRows(ctx, s.logged(),
			"SELECT "+transcriptColumns+" FROM transcripts AS t ORDER BY t.uuid", "transcript", scanTranscript)
	} else {
		transcripts, err = s.cachedTranscripts(ctx)
	}
	if err != nil {
		return nil, err
	}
	return s.clearNames(ctx, transcripts), nil
}

// cachedTranscripts returns the cached transcripts under their engine titles.
func (s *Store) cachedTranscripts(ctx context.Context) ([]Transcript, error) {
	transcripts, _, err := s.transcripts.rows(ctx, s.db, supersede)
	return transcripts, err
}

// supersede derives Superseded, which names another row that may have come or
// gone without this one being written: it is taken from the table as it is
// now, as transcriptSupersededSQL takes it.
func supersede(cache *rowCache[Transcript]) {
	for position := range cache.sorted {
		transcript := &cache.sorted[position]
		successor := false
		if transcript.ContinuedIn != "" && transcript.ContinuedIn != transcript.UUID {
			_, successor = cache.find(transcript.ContinuedIn)
		}
		transcript.Superseded = successor
	}
}

// Rollouts returns all rollouts ordered by ID.
func (s *Store) Rollouts(ctx context.Context) ([]Rollout, error) {
	if s.readOnly || s.rollouts == nil {
		return queryRows(ctx, s.logged(), "SELECT "+rolloutColumns+" FROM rollouts ORDER BY id", "rollout", scanRollout)
	}
	rollouts, _, err := s.rollouts.rows(ctx, s.db, nil)
	return rollouts, err
}

// rows brings the cache up to the table's present state in one read
// transaction and returns a copy of it ordered by key, with the write count it
// was read at. derive, when set, recomputes fields that depend on other rows
// after any change.
func (cache *rowCache[T]) rows(
	ctx context.Context, db *sql.DB, derive func(*rowCache[T]),
) (rows []T, seq int64, err error) {
	err = cache.view(ctx, db, derive, func() {
		rows, seq = append(make([]T, 0, len(cache.sorted)), cache.sorted...), cache.seq
	})
	return rows, seq, err
}

// view is rows for a reader that needs no copy: read sees sorted and seq as
// they stand, holds the cache while it runs and writes neither.
func (cache *rowCache[T]) view(
	ctx context.Context, db *sql.DB, derive func(*rowCache[T]), read func(),
) error {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if err := cache.update(ctx, db, derive); err != nil {
		return err
	}
	read()
	return nil
}

// update brings sorted up to the table; the caller holds mu.
func (cache *rowCache[T]) update(
	ctx context.Context, db *sql.DB, derive func(*rowCache[T]),
) (returnErr error) {
	var saved rowSnapshot[T]
	if !cache.loaded {
		// Read before the transaction: the two tables share one connection.
		saved = readSnapshot(ctx, cache.snapshotPath(), cache.fields)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin %s read: %w", cache.table, err)
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			returnErr = errors.Join(returnErr, fmt.Errorf("end %s read: %w", cache.table, err))
		}
	}()
	changed, err := cache.refresh(ctx, tx, saved)
	if err != nil {
		// A half-applied refresh is never trusted: the next read starts over.
		cache.loaded, cache.sorted = false, nil
		return err
	}
	if changed && derive != nil {
		derive(cache)
	}
	return nil
}

// find returns the position id has, or would have, in sorted.
func (cache *rowCache[T]) find(id string) (int, bool) {
	return sort.Find(len(cache.sorted), func(position int) int {
		return strings.Compare(id, cache.id(&cache.sorted[position]))
	})
}

// refresh applies every write since the last read, or since saved, and reports
// whether any happened. Every row written after the last read carries a seq
// above it, and every row at or below it was read then, so once the written
// rows are in the cache it holds every row the table does; a count above the
// table's means rows were deleted, and only then are the keys read to drop
// them.
func (cache *rowCache[T]) refresh(ctx context.Context, tx *sql.Tx, saved rowSnapshot[T]) (bool, error) {
	var seq int64
	if err := queryLogged(ctx, tx, "SELECT value FROM row_seq WHERE id=1", 1, func(row rowScanner) error {
		return row.Scan(&seq)
	}); err != nil {
		return false, fmt.Errorf("read the index write count: %w", err)
	}
	if !cache.loaded {
		current, err := cache.isCurrent(ctx, tx, saved)
		if err != nil {
			return false, err
		}
		if current {
			cache.loaded, cache.seq, cache.sorted, cache.unsaved = true, saved.Seq, saved.rows, 0
		}
	}
	if cache.loaded && seq == cache.seq {
		return false, nil
	}
	if seq < cache.seq {
		// The count went back: the file was restored or rebuilt in place, so
		// a row at or below the last count may be new. Read it whole again.
		cache.loaded = false
	}
	query, arguments := "SELECT "+cache.columns+" FROM "+cache.table+" AS t", []any{}
	if cache.loaded {
		query, arguments = query+" WHERE t.seq>?", []any{cache.seq}
	} else {
		cache.sorted = nil
	}
	var written []T
	if err := queryLogged(ctx, tx, query, -1, func(row rowScanner) error {
		var item T
		if err := row.Scan(cache.fields(&item)...); err != nil {
			return err
		}
		written = append(written, item)
		return nil
	}, arguments...); err != nil {
		return false, fmt.Errorf("query %s: %w", cache.table, err)
	}
	cache.unsaved += len(written)
	cache.apply(written)
	if cache.loaded {
		if err := cache.dropDeleted(ctx, tx); err != nil {
			return false, err
		}
	}
	cache.loaded, cache.seq = true, seq
	return true, nil
}

// apply puts the written rows in sorted, each over the row its key had.
func (cache *rowCache[T]) apply(written []T) {
	var added []T
	if len(cache.sorted) == 0 {
		added = written
	} else {
		for index := range written {
			if position, found := cache.find(cache.id(&written[index])); found {
				cache.sorted[position] = written[index]
			} else {
				added = append(added, written[index])
			}
		}
	}
	if len(added) == 0 {
		return
	}
	cache.sorted = append(cache.sorted, added...)
	sort.Slice(cache.sorted, func(left, right int) bool {
		return cache.id(&cache.sorted[left]) < cache.id(&cache.sorted[right])
	})
}

func (cache *rowCache[T]) dropDeleted(ctx context.Context, tx *sql.Tx) error {
	var count int
	if err := queryLogged(ctx, tx, "SELECT count(*) FROM "+cache.table, 1, func(row rowScanner) error {
		return row.Scan(&count)
	}); err != nil {
		return fmt.Errorf("count %s: %w", cache.table, err)
	}
	if count == len(cache.sorted) {
		return nil
	}
	present := make(map[string]struct{}, count)
	if err := queryLogged(ctx, tx, "SELECT "+cache.key+" FROM "+cache.table, -1, func(row rowScanner) error {
		var id string
		if err := row.Scan(&id); err != nil {
			return err
		}
		present[id] = struct{}{}
		return nil
	}); err != nil {
		return fmt.Errorf("read %s keys: %w", cache.table, err)
	}
	cache.sorted = slices.DeleteFunc(cache.sorted, func(row T) bool {
		_, found := present[cache.id(&row)]
		return !found
	})
	return nil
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
