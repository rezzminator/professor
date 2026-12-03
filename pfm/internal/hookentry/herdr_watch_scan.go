package hookentry

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"syscall"
	"time"

	pfmtranscript "github.com/rezzminator/professor/pfm/internal/transcript"
)

// scan reads the complete lines appended since the last scan up to the first
// interrupt entry, and reports when Claude wrote it. An unfinished last line
// is left for the next scan; a transcript that is gone, unreadable or shorter
// than what was read is an error.
func (watch *herdrWatch) scan() (time.Time, bool, error) {
	// Opened without blocking and checked through the open file: a FIFO put in
	// the transcript's place would otherwise hold the open, and the watch, forever.
	// O_NOCTTY: the watcher leads its own session, so a terminal put there
	// would otherwise become its controlling terminal.
	file, err := os.OpenFile(watch.transcript, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if errors.Is(err, fs.ErrNotExist) && !watch.opened && watch.fresh == 0 {
		return time.Time{}, false, nil // not yet created: the engine's end still bounds the wait
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("read transcript %s: %w", watch.transcript, err)
	}
	defer func() { _ = file.Close() }()
	watch.opened = true
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a regular file", info.Mode().Type())
	}
	switch {
	case err != nil:
		return time.Time{}, false, fmt.Errorf("read transcript %s: %w", watch.transcript, err)
	case info.Size() < watch.offset:
		return time.Time{}, false, fmt.Errorf("transcript %s shrank to %d bytes below the %d already read",
			watch.transcript, info.Size(), watch.offset)
	case info.Size() == watch.offset:
		return time.Time{}, false, nil
	}
	if _, err := file.Seek(watch.offset, io.SeekStart); err != nil {
		return time.Time{}, false, fmt.Errorf("read transcript %s at %d: %w", watch.transcript, watch.offset, err)
	}
	reader := bufio.NewReaderSize(io.LimitReader(file, info.Size()-watch.offset), herdrWatchLineBytes)
	for {
		line, err := reader.ReadSlice('\n')
		switch {
		case err == nil:
			if at, found := claudeInterrupt(line); found && !watch.skipping && watch.counts(at, watch.offset) {
				watch.offset += int64(len(line))
				return at, true, nil
			}
			watch.skipping = false
		case errors.Is(err, bufio.ErrBufferFull):
			watch.skipping = true
		case errors.Is(err, io.EOF):
			if watch.skipping {
				watch.offset += int64(len(line))
			}
			return time.Time{}, false, nil
		default:
			return time.Time{}, false, fmt.Errorf("read transcript %s at %d: %w", watch.transcript, watch.offset, err)
		}
		watch.offset += int64(len(line))
	}
}

// claudeInterrupt reports whether one transcript line is the main thread's
// user entry whose content (a string, or one of its text blocks) is Claude's
// interrupt marker, and when Claude wrote it (zero when the entry names no
// readable time). A sub-agent's entry, an entry of another type re-carrying
// the text (the next API request's blob), a prompt that only mentions it and
// a torn line are not.
func claudeInterrupt(line []byte) (time.Time, bool) {
	if !bytes.Contains(line, []byte(pfmtranscript.ClaudeInterruptMarker)) {
		return time.Time{}, false
	}
	var entry struct {
		Type        string `json:"type"`
		IsSidechain bool   `json:"isSidechain"`
		Timestamp   string `json:"timestamp"`
		Message     struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &entry) != nil || entry.Type != "user" || entry.IsSidechain {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, entry.Timestamp)
	if err != nil {
		at = time.Time{}
	}
	var text string
	if json.Unmarshal(entry.Message.Content, &text) == nil {
		return at, pfmtranscript.ClaudeInterrupted(text)
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(entry.Message.Content, &blocks) != nil {
		return time.Time{}, false
	}
	for _, block := range blocks {
		if block.Type == "text" && pfmtranscript.ClaudeInterrupted(block.Text) {
			return at, true
		}
	}
	return time.Time{}, false
}
