package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// rowCache is one index table (transcripts or rollouts) as this Store last
// read it. Every write to either table moves row_seq and stamps the written
// row's seq (row_seq.sql), so a repeated read asks only for the rows
// written since the last one, and an unchanged row_seq asks for nothing more:
// a long-lived reader (the Herdr indicator painter's held Store) rereads what
// changed instead of the whole table each scan. A one-shot reader starts the
// same way, from the rows an earlier process saved (rowsnapshot.go).
type rowCache[T any] struct {
	mu      sync.Mutex
	table   string
	key     string
	columns string
	id      func(*T) string
	fields  func(*T, []any) []any
	// snapshot is the file the rows are saved in, "" for a database that is no
	// file to save beside.
	snapshot string

	loaded bool
	seq    int64
	sorted []T // by id
	// behind counts the rows read or dropped since the snapshot was current.
	behind int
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
	return s.transcripts.rows(ctx, s.db, func(sorted []Transcript) {
		// Superseded names another row, which may have come or gone
		// without this one being written: it is taken from the table as
		// it is now, as transcriptSupersededSQL takes it.
		for index := range sorted {
			transcript := &sorted[index]
			successor := false
			if transcript.ContinuedIn != "" && transcript.ContinuedIn != transcript.UUID {
				_, successor = slices.BinarySearchFunc(sorted, transcript.ContinuedIn,
					func(row Transcript, uuid string) int { return strings.Compare(row.UUID, uuid) })
			}
			transcript.Superseded = successor
		}
	})
}

// Rollouts returns all rollouts ordered by ID.
func (s *Store) Rollouts(ctx context.Context) ([]Rollout, error) {
	if s.readOnly || s.rollouts == nil {
		return queryRows(ctx, s.logged(), "SELECT "+rolloutColumns+" FROM rollouts ORDER BY id", "rollout", scanRollout)
	}
	return s.rollouts.rows(ctx, s.db, nil)
}

// rows brings the cache up to the table's present state in one read
// transaction and returns a copy of it ordered by key. derive, when set,
// recomputes fields that depend on other rows after any change.
func (cache *rowCache[T]) rows(ctx context.Context, db *sql.DB, derive func([]T)) ([]T, error) {
	rows, _, err := cache.rowsAt(ctx, db, derive)
	return rows, err
}

// rowsAt is rows with the write count they were read at.
func (cache *rowCache[T]) rowsAt(ctx context.Context, db *sql.DB, derive func([]T)) ([]T, int64, error) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if err := cache.read(ctx, db, derive); err != nil {
		// A half-applied refresh is never trusted: the next read starts over.
		cache.loaded, cache.sorted = false, nil
		return nil, 0, err
	}
	cache.save(ctx, db)
	return slices.Clone(cache.sorted), cache.seq, nil
}

// read brings the cache up to the table's state at one read transaction.
func (cache *rowCache[T]) read(ctx context.Context, db *sql.DB, derive func([]T)) (returnErr error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin %s read: %w", cache.table, err)
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			returnErr = errors.Join(returnErr, fmt.Errorf("end %s read: %w", cache.table, err))
		}
	}()
	changed, err := cache.refresh(ctx, tx)
	if err == nil && changed && derive != nil {
		derive(cache.sorted)
	}
	return err
}

// refresh applies every write since the last read and reports whether any
// happened. Every row written after the last read carries a seq above it, and
// every row at or below it was read then, so once the written rows are in the
// cache it holds every row the table does; a count above the table's means
// rows were deleted, and only then are the keys read to drop them.
func (cache *rowCache[T]) refresh(ctx context.Context, tx *sql.Tx) (bool, error) {
	var seq int64
	if err := queryLogged(ctx, tx, "SELECT value FROM row_seq WHERE id=1", 1, func(row rowScanner) error {
		return row.Scan(&seq)
	}); err != nil {
		return false, fmt.Errorf("read the index write count: %w", err)
	}
	if seq < cache.seq {
		// The count went back: the file was restored or rebuilt in place, so
		// a row at or below the last count may be new. Read it whole again.
		cache.loaded = false
	}
	if !cache.loaded {
		if err := cache.load(ctx, tx, seq); err != nil {
			return false, err
		}
	}
	if cache.loaded && seq == cache.seq {
		return false, nil
	}
	query, arguments := "SELECT "+cache.columns+" FROM "+cache.table+" AS t", []any{}
	if !cache.loaded {
		cache.sorted, cache.behind = nil, 0
	} else {
		query, arguments = query+" WHERE t.seq>?", []any{cache.seq}
	}
	var written []T
	var fields []any
	if err := queryLogged(ctx, tx, query, -1, func(row rowScanner) error {
		var item T
		fields = cache.fields(&item, fields[:0])
		if err := row.Scan(fields...); err != nil {
			return err
		}
		written = append(written, item)
		return nil
	}, arguments...); err != nil {
		return false, fmt.Errorf("query %s: %w", cache.table, err)
	}
	cache.behind += len(written)
	cache.merge(written)
	if cache.loaded {
		if err := cache.dropDeleted(ctx, tx); err != nil {
			return false, err
		}
	}
	cache.loaded, cache.seq = true, seq
	return true, nil
}

// merge puts the written rows into the sorted ones, each over the row it replaces.
func (cache *rowCache[T]) merge(written []T) {
	slices.SortFunc(written, func(left, right T) int {
		return strings.Compare(cache.id(&left), cache.id(&right))
	})
	if len(cache.sorted) == 0 {
		cache.sorted = written
		return
	}
	merged := make([]T, 0, len(cache.sorted)+len(written))
	kept := 0
	for index := range written {
		id := cache.id(&written[index])
		for kept < len(cache.sorted) && cache.id(&cache.sorted[kept]) < id {
			merged = append(merged, cache.sorted[kept])
			kept++
		}
		if kept < len(cache.sorted) && cache.id(&cache.sorted[kept]) == id {
			kept++
		}
		merged = append(merged, written[index])
	}
	cache.sorted = append(merged, cache.sorted[kept:]...)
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
	cache.behind += snapshotDeleteWeight * (len(cache.sorted) - count)
	cache.sorted = slices.DeleteFunc(cache.sorted, func(row T) bool {
		_, found := present[cache.id(&row)]
		return !found
	})
	return nil
}
