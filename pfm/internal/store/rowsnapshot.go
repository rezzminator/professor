package store

import (
	"bufio"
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
	"path/filepath"
	"unsafe"

	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// snapshotLag is how many rows a process may read from the table past the
// saved snapshot before it saves a newer one.
const snapshotLag = 512

// snapshotTable is the checksum's polynomial, the one the CPU computes.
var snapshotTable = crc32.MakeTable(crc32.Castagnoli)

// snapshotHeader is a snapshot file's first line. The file holds a table's
// rows as they were when ID named them, a rowCache's at write count Seq:
// Numbers bytes of varints (a string's length, an integer or a flag, by the
// table's fields function), then Text bytes, every string in the same order.
// One read and one allocation replace a decode of the whole table, whose
// prompts are most of its bytes. No library fits: the strings must stay one
// shared buffer.
type snapshotHeader struct {
	ID      string
	Columns string
	Seq     int64
	Rows    int
	Numbers int64
	Text    int64
	Sum     uint32
}

type rowSnapshot[T any] struct {
	snapshotHeader
	rows []T
}

func (cache *rowCache[T]) snapshotPath() string { return cache.database + "." + cache.table + ".rows" }

// snapshotMeta is where the database names the one file that is its snapshot:
// a database restored, rebuilt or deleted beside the file names another or none.
func (cache *rowCache[T]) snapshotMeta() string { return "row_snapshot_" + cache.table }

// readSnapshot returns the snapshot saved at path, or an empty one, which is
// never current, when there is none this binary can read.
func readSnapshot[T any](ctx context.Context, path string, fields func(*T) []any) rowSnapshot[T] {
	saved, err := decodeSnapshot(path, fields)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			obs.Logger(ctx).Warn("store.row_snapshot.unreadable", "path", path, obs.FieldErr, err.Error())
		}
		return rowSnapshot[T]{}
	}
	return saved
}

// isCurrent reports whether saved is the snapshot this database names.
func (cache *rowCache[T]) isCurrent(ctx context.Context, tx *sql.Tx, saved rowSnapshot[T]) (bool, error) {
	if saved.ID == "" || saved.Columns != cache.columns {
		return false, nil
	}
	var named string
	if err := queryLogged(ctx, tx, "SELECT value FROM meta WHERE key=?", -1, func(row rowScanner) error {
		return row.Scan(&named)
	}, cache.snapshotMeta()); err != nil {
		return false, fmt.Errorf("read the %s snapshot's name: %w", cache.table, err)
	}
	return named == saved.ID, nil
}

func decodeSnapshot[T any](path string, fields func(*T) []any) (saved rowSnapshot[T], err error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return saved, err
	}
	line, body, _ := bytes.Cut(content, []byte{'\n'})
	header := snapshotHeader{}
	if err := json.Unmarshal(line, &header); err != nil {
		return saved, fmt.Errorf("decode header: %w", err)
	}
	if header.Numbers < 0 || header.Text < 0 || header.Rows < 0 || int64(header.Rows) > header.Numbers ||
		header.Numbers+header.Text != int64(len(body)) {
		return saved, fmt.Errorf("a %d-byte file does not hold what its header says", len(content))
	}
	if crc32.Checksum(body, snapshotTable) != header.Sum {
		return saved, errors.New("checksum mismatch")
	}
	numbers := body[:header.Numbers]
	// The strings are the read bytes themselves, which nothing writes again: a
	// copy of them would be most of the read's cost.
	rest := unsafe.String(unsafe.SliceData(body[header.Numbers:]), header.Text)
	rows := make([]T, header.Rows)
	for index := range rows {
		for _, field := range fields(&rows[index]) {
			number, size := binary.Varint(numbers)
			if size <= 0 {
				return saved, errors.New("numbers end early")
			}
			numbers = numbers[size:]
			switch value := field.(type) {
			case *string:
				if number < 0 || number > int64(len(rest)) {
					return saved, errors.New("text ends early")
				}
				*value, rest = rest[:number], rest[number:]
			case *int64:
				*value = number
			case *bool:
				*value = number != 0
			default:
				return saved, fmt.Errorf("no encoding for %T", field)
			}
		}
	}
	return rowSnapshot[T]{snapshotHeader: header, rows: rows}, nil
}

// saveSnapshots saves each table's rows whose snapshot fell behind. A failure
// costs the next process its head start, nothing more: it is logged.
func (s *Store) saveSnapshots(ctx context.Context) {
	if s.readOnly || s.transcripts == nil || sqlitedb.ChangeStamp(s.path) == "" {
		return // no file to save beside
	}
	for _, err := range []error{s.transcripts.save(ctx, s), s.rollouts.save(ctx, s)} {
		if err != nil {
			obs.Logger(ctx).Warn("store.row_snapshot.unsaved", obs.FieldErr, err.Error())
		}
	}
}

func (cache *rowCache[T]) save(ctx context.Context, s *Store) error {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if !cache.loaded || cache.unsaved <= snapshotLag {
		return nil
	}
	header := snapshotHeader{ID: rand.Text(), Columns: cache.columns, Seq: cache.seq}
	if err := writeSnapshot(cache.snapshotPath(), header, cache.sorted, cache.fields); err != nil {
		return fmt.Errorf("save the %s snapshot: %w", cache.table, err)
	}
	// Named after the file is in place: a reader between the two finds a file
	// the database does not name and reads the table.
	if err := s.SetMeta(ctx, cache.snapshotMeta(), header.ID); err != nil {
		return err
	}
	cache.unsaved = 0
	return nil
}

// writeSnapshot saves rows at path under header's ID, Columns and Seq.
func writeSnapshot[T any](
	path string, header snapshotHeader, rows []T, fields func(*T) []any,
) (returnErr error) {
	header.Rows = len(rows)
	var numbers []byte
	var text []string
	for index := range rows {
		for _, field := range fields(&rows[index]) {
			switch value := field.(type) {
			case *string:
				numbers = binary.AppendVarint(numbers, int64(len(*value)))
				header.Text += int64(len(*value))
				text = append(text, *value)
			case *int64:
				numbers = binary.AppendVarint(numbers, *value)
			case *bool:
				numbers = binary.AppendVarint(numbers, int64(boolInteger(*value)))
			default:
				return fmt.Errorf("no encoding for %T", field)
			}
		}
	}
	header.Numbers = int64(len(numbers))
	header.Sum = crc32.Update(0, snapshotTable, numbers)
	for _, value := range text {
		header.Sum = crc32.Update(header.Sum, snapshotTable, []byte(value))
	}
	line, err := json.Marshal(header)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	placed := false
	defer func() {
		if !placed {
			returnErr = errors.Join(returnErr, file.Close(), os.Remove(file.Name()))
		}
	}()
	writer := bufio.NewWriterSize(file, 256<<10)
	for _, part := range [][]byte{line, {'\n'}, numbers} {
		if _, err := writer.Write(part); err != nil {
			return err
		}
	}
	for _, value := range text {
		if _, err := writer.WriteString(value); err != nil {
			return err
		}
	}
	if err := writer.Flush(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	placed = true
	return file.Close()
}
