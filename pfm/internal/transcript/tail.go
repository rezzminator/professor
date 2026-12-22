package transcript

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
)

// maxTailLine bounds how far ReadTailLines reads back to reach the start of a
// last line longer than its window.
const maxTailLine = 32 << 20

// tailChunk is how much ReadTailLines reads per step while it looks for the
// start of a last line longer than its window.
const tailChunk = 64 << 10

// ReadTailLines returns the last up to limit bytes of path, cut to whole lines: a
// tail that starts mid-file drops its first, partial line. whole reports that
// the tail starts at the file's first byte, so there is nothing further back.
// A last line longer than limit is read further: the tail is that whole line
// with limit bytes of whole lines before it, so the lines a caller came for are
// not hidden behind one very large entry. A last line past maxTailLine is an
// error that says so, never an empty tail.
func ReadTailLines(path string, limit int64) (data []byte, whole bool, err error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, false, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("close %s: %w", path, closeErr)
		}
	}()
	info, err := file.Stat()
	if err != nil {
		return nil, false, fmt.Errorf("stat %s: %w", path, err)
	}
	size := info.Size()
	start := max(0, size-limit)
	data, err = readRange(file, path, start, size)
	if err != nil {
		return nil, false, err
	}
	if start == 0 {
		return data, true, nil
	}
	if bytes.IndexByte(bytes.TrimSuffix(data, []byte{'\n'}), '\n') < 0 {
		// The window lies inside the last line: find where that line starts.
		lastStart, err := lastLineStart(file, path, start, size)
		if err != nil {
			return nil, false, err
		}
		// One byte more than limit, so the cut below drops a line before the
		// last one and never the last one itself.
		start = max(0, lastStart-limit-1)
		if data, err = readRange(file, path, start, size); err != nil {
			return nil, false, err
		}
		if start == 0 {
			return data, true, nil
		}
	}
	return data[bytes.IndexByte(data, '\n')+1:], false, nil
}

// tailReadChunk is how much eachLineBackward reads per step; tests shrink it so
// lines cross chunk boundaries.
var tailReadChunk int64 = tailChunk

// tailBackward is Tail over a plain file, read from its end (eachLineBackward):
// it parses each line exactly as the forward read does (parseLine), newest
// first, and stops at the first entry older than the lastN it keeps, so it
// costs the tail, never the whole file. A malformed complete line is counted
// only among the lines it read; a last line without its newline is a write in
// flight, read but never counted malformed.
func tailBackward(
	ctx context.Context,
	path, engine string,
	lastN, maxBytes int,
) (entries []Entry, truncated bool, returnErr error) {
	malformed := 0
	defer func() { warnMalformedLines(path, malformed) }()
	newest := make([]Entry, 0, lastN)
	err := eachLineBackward(ctx, path, func(line []byte) bool {
		entry, ok, bad := parseLine(line, engine)
		if bad && line[len(line)-1] == '\n' {
			malformed++
		}
		if !ok {
			return true
		}
		if len(newest) == lastN {
			truncated = true
			return false
		}
		newest = append(newest, capEntry(entry, maxBytes))
		return true
	})
	if err != nil {
		return nil, false, err
	}
	slices.Reverse(newest)
	return newest, truncated, nil
}

// eachLineBackward calls visit with each line of the plain file at path,
// newest first, its newline kept (the last line may have none), until visit
// returns false or the file's start; it reads the file from its end in chunks,
// so it costs only the lines visited.
func eachLineBackward(ctx context.Context, path string, visit func(line []byte) bool) (returnErr error) {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() {
		if err := file.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close transcript %s: %w", path, err))
		}
	}()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("stat transcript %s: %w", path, err)
	}
	// carry is the end of a line whose start lies before end; a chunk at least
	// as long as carry keeps a very long line's reads doubling, not quadratic.
	var carry []byte
	for end := info.Size(); end > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		begin := max(0, end-max(tailReadChunk, int64(len(carry))))
		buf, err := readRange(file, path, begin, end)
		if err != nil {
			return err
		}
		buf = append(buf, carry...)
		stop := len(buf)
		for stop > 0 {
			// The line ending at stop starts after the previous newline; its
			// own newline, if it has one, is buf[stop-1].
			at := bytes.LastIndexByte(buf[:stop-1], '\n')
			if at < 0 && begin > 0 {
				break
			}
			line := buf[at+1 : stop]
			stop = at + 1
			if !visit(line) {
				return nil
			}
		}
		carry, end = buf[:stop], begin
	}
	return nil
}

// capEntry cuts entry's text and tool input to maxBytes; 0 keeps them whole.
func capEntry(entry Entry, maxBytes int) Entry {
	if maxBytes > 0 {
		entry.Text = Truncate(entry.Text, maxBytes)
		entry.Input = Truncate(entry.Input, maxBytes)
	}
	return entry
}

// readRange reads path's bytes from start to end.
func readRange(file *os.File, path string, start, end int64) ([]byte, error) {
	data := make([]byte, end-start)
	if _, err := file.ReadAt(data, start); err != nil && err != io.EOF {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return data, nil
}

// lastLineStart is the offset where the last line of the size-byte file begins,
// found by reading back in chunks from before: the last line is known to reach
// at least that far. A line longer than maxTailLine is an error.
func lastLineStart(file *os.File, path string, before, size int64) (int64, error) {
	lastStart := int64(0)
	for end := before; end > 0 && size-end <= maxTailLine; {
		begin := max(0, end-tailChunk)
		chunk, err := readRange(file, path, begin, end)
		if err != nil {
			return 0, err
		}
		if at := bytes.LastIndexByte(chunk, '\n'); at >= 0 {
			lastStart = begin + int64(at) + 1
			break
		}
		end = begin
	}
	if size-lastStart > maxTailLine {
		return 0, fmt.Errorf("last line of %s is longer than %d bytes", path, int64(maxTailLine))
	}
	return lastStart, nil
}

// ErrNoUUIDEvent is LastUUIDEvent's answer for a Claude transcript holding no
// turn to continue from, such as one a chat named at birth and ended before its
// first prompt wrote with only its title.
var ErrNoUUIDEvent = errors.New("no uuid-bearing event")

// LastUUIDEvent is the last event of a Claude transcript that carries a uuid,
// the one a resumed turn continues from. A torn line costs that line alone.
func LastUUIDEvent(raw []byte) (map[string]any, error) {
	var tail map[string]any
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, tailChunk), maxTailLine)
	for scanner.Scan() {
		var event map[string]any
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			continue // one torn line costs that line; Append separates a torn tail
		}
		if id, _ := event["uuid"].(string); id != "" {
			tail = event
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan transcript for its last uuid-bearing event: %w", err)
	}
	if tail == nil {
		return nil, ErrNoUUIDEvent
	}
	return tail, nil
}
