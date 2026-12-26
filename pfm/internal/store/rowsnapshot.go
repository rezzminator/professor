package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io/fs"
	"os"
	"unsafe"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

const (
	// snapshotLag is how many rows a process may read from the table past the
	// saved snapshot before it saves a newer one.
	snapshotLag = 512
	// snapshotDeleteWeight is how many of those one deleted row counts for:
	// until a newer snapshot is saved it costs every reader the table's keys.
	snapshotDeleteWeight = 64
)

// snapshotSums is the checksum's polynomial, the one the CPU computes.
var snapshotSums = crc32.MakeTable(crc32.Castagnoli)

// snapshotHeader is a snapshot file's first line. The file holds a table's
// rows as they were at write count Seq: Numbers bytes of varints (a string's
// length, an integer or a flag, in the order of the table's fields), then Text
// bytes, every string in the same order. Sum covers the numbers, which every
// load reads anyway; the text is mapped, so a load costs only the pages its
// reader looks at. Hand-written: no codec leaves the strings in place.
type snapshotHeader struct {
	ID      string
	Format  string
	Seq     int64
	Rows    int
	Numbers int
	Text    int
	Sum     uint32
}

// rowSnapshotPath is where database's table is saved: beside it, or nowhere
// for a database served from memory.
func rowSnapshotPath(database, table string) string {
	if sqlitedb.ChangeStamp(database) == "" {
		return ""
	}
	return database + "." + table + ".rows"
}

// snapshotFormat names what a snapshot's rows hold: a binary with other
// columns or another schema reads the table.
func (cache *rowCache[T]) snapshotFormat() string {
	return fmt.Sprintf("%d %s", SchemaVersion, cache.columns)
}

// snapshotMeta is where the database names the one file that is its snapshot:
// a database restored, rebuilt or replaced beside the file names another or none.
func (cache *rowCache[T]) snapshotMeta() string { return "row_snapshot_" + cache.table }

// load starts an empty cache from the saved snapshot, when the database names
// it and it is not ahead of the table's write count seq. Anything else leaves
// the cache empty: the table is read whole.
func (cache *rowCache[T]) load(ctx context.Context, tx *sql.Tx, seq int64) error {
	if cache.snapshot == "" {
		return nil
	}
	var named string
	if err := queryLogged(ctx, tx, "SELECT value FROM meta WHERE key=?", -1, func(row rowScanner) error {
		return row.Scan(&named)
	}, cache.snapshotMeta()); err != nil {
		return fmt.Errorf("read the %s snapshot's name: %w", cache.table, err)
	}
	if named == "" {
		return nil
	}
	header, rows, err := readSnapshot(cache.snapshot, named, cache.snapshotFormat(), cache.fields)
	if err != nil {
		snapshotUnread(ctx, cache.snapshot, err)
		return nil
	}
	if rows == nil || header.Seq > seq {
		return nil
	}
	cache.loaded, cache.seq, cache.sorted, cache.behind = true, header.Seq, rows, 0
	return nil
}

// snapshotUnread logs a snapshot this process could not read; a missing one is
// no failure.
func snapshotUnread(ctx context.Context, path string, err error) {
	if !errors.Is(err, fs.ErrNotExist) {
		obs.Logger(ctx).Warn("store.row_snapshot.unreadable", "path", path, obs.FieldErr, err.Error())
	}
}

// save writes the cache's rows once they are more than snapshotLag past the
// saved ones. A failure costs the next process its head start, nothing more:
// it is logged, and this process does not try again before the next lag.
func (cache *rowCache[T]) save(ctx context.Context, db *sql.DB) {
	if cache.snapshot == "" || cache.behind <= snapshotLag {
		return
	}
	cache.behind = 0
	header := snapshotHeader{ID: rand.Text(), Format: cache.snapshotFormat(), Seq: cache.seq}
	err := writeSnapshot(cache.snapshot, header, cache.sorted, cache.fields)
	if err == nil {
		// Named after the file is in place: a reader between the two finds a
		// file the database does not name and reads the table.
		err = setMeta(ctx, loggedDB{Kind: storeKind, DB: db}, cache.snapshotMeta(), header.ID)
	}
	if err != nil {
		obs.Logger(ctx).Warn("store.row_snapshot.unsaved", "path", cache.snapshot, obs.FieldErr, err.Error())
	}
}

// readSnapshot returns the rows saved at path under id and format; no rows and
// no error when the file there is another one.
func readSnapshot[T any](
	path, id, format string, fields func(*T, []any) []any,
) (header snapshotHeader, rows []T, err error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return header, nil, err
	}
	line, body, _ := bytes.Cut(content, []byte{'\n'})
	if err := json.Unmarshal(line, &header); err != nil {
		return header, nil, fmt.Errorf("decode header: %w", err)
	}
	if header.ID != id || header.Format != format {
		return header, nil, nil
	}
	if header.Numbers < 0 || header.Text < 0 || header.Rows < 0 || header.Rows > header.Numbers ||
		header.Numbers+header.Text != len(body) {
		return header, nil, fmt.Errorf("a %d-byte file does not hold what its header says", len(content))
	}
	numbers, text := body[:header.Numbers], body[header.Numbers:]
	if crc32.Checksum(numbers, snapshotSums) != header.Sum {
		return header, nil, errors.New("checksum mismatch")
	}
	// The strings are the bytes read, which nothing writes again: they are freed
	// with the last row holding one.
	rest := unsafe.String(unsafe.SliceData(text), len(text))
	rows = make([]T, header.Rows)
	var pointers []any
	for index := range rows {
		pointers = fields(&rows[index], pointers[:0])
		for _, field := range pointers {
			number, size := binary.Varint(numbers)
			if size <= 0 {
				return header, nil, errors.New("numbers end early")
			}
			numbers = numbers[size:]
			switch value := field.(type) {
			case *string:
				if number < 0 || number > int64(len(rest)) {
					return header, nil, errors.New("text ends early")
				}
				*value, rest = rest[:number], rest[number:]
			case *int64:
				*value = number
			case *bool:
				*value = number != 0
			default:
				return header, nil, fmt.Errorf("no decoding for %T", field)
			}
		}
	}
	return header, rows, nil
}

// writeSnapshot saves rows at path under header's ID, Format and Seq.
func writeSnapshot[T any](path string, header snapshotHeader, rows []T, fields func(*T, []any) []any) error {
	header.Rows = len(rows)
	var numbers []byte
	var texts []string
	var pointers []any
	for index := range rows {
		pointers = fields(&rows[index], pointers[:0])
		for _, field := range pointers {
			switch value := field.(type) {
			case *string:
				numbers = binary.AppendVarint(numbers, int64(len(*value)))
				header.Text += len(*value)
				texts = append(texts, *value)
			case *int64:
				numbers = binary.AppendVarint(numbers, *value)
			case *bool:
				numbers = binary.AppendVarint(numbers, int64(boolInteger(*value)))
			default:
				return fmt.Errorf("no encoding for %T", field)
			}
		}
	}
	header.Numbers = len(numbers)
	header.Sum = crc32.Checksum(numbers, snapshotSums)
	line, err := json.Marshal(header)
	if err != nil {
		return fmt.Errorf("encode header: %w", err)
	}
	content := make([]byte, 0, len(line)+1+len(numbers)+header.Text)
	content = append(append(append(content, line...), '\n'), numbers...)
	for _, value := range texts {
		content = append(content, value...)
	}
	return atomicfile.Write(path, content, 0o600)
}
