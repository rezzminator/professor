// Package sessiontier is the model and effort a Claude chat runs on now, as its
// main statusline last recorded them: one small file per session in the SID
// directory, written by the statusline, read by the picker's rows and by a
// relaunch, which keeps a model or effort the person switched to in the chat.
package sessiontier

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Record is the model id and effort level Claude Code reported for a session;
// either is "" when it reported none.
type Record struct {
	Level string `json:"level"`
	Model string `json:"model"`
}

// RecordPath is the file sessionID's record is kept in.
func RecordPath(sidDir, sessionID string) string {
	return filepath.Join(sidDir, paths.SIDEffortPrefix+sessionID)
}

// WriteRecord replaces the session's record whole, so a reader of it mid-write sees
// the old record or the new one; an empty level is recorded too, so a session
// that dropped its effort never keeps a stale one.
func WriteRecord(sidDir, sessionID string, record Record) error {
	encoded, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode session effort: %w", err)
	}
	if err := os.MkdirAll(sidDir, 0o700); err != nil {
		return fmt.Errorf("create session effort directory %s: %w", sidDir, err)
	}
	path := RecordPath(sidDir, sessionID)
	if err := atomicfile.Write(path, append(encoded, '\n'), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// ReadRecord is the record kept for sessionID. No directory, no session or no record
// yet is the zero record and no error; a record that exists but cannot be read
// or parsed is an error naming its path.
func ReadRecord(sidDir, sessionID string) (Record, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sidDir == "" || sessionID == "" {
		return Record{}, nil
	}
	path := RecordPath(sidDir, sessionID)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Record{}, nil
	}
	if err != nil {
		return Record{}, fmt.Errorf("read %s: %w", path, err)
	}
	var record Record
	if err := json.Unmarshal(raw, &record); err != nil {
		return Record{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return record, nil
}

var (
	bracketMarker = lazyregexp.MustCompile(`\[[^\]]*\]$`)
	snapshotDate  = lazyregexp.MustCompile(`-\d{8}$`)
)

// SplitMarker is a model id without its trailing bracketed marker, such as
// [1m], and that marker.
func SplitMarker(id string) (bare, marker string) {
	id = strings.TrimSpace(id)
	bare = bracketMarker.ReplaceAllString(id, "")
	return bare, id[len(bare):]
}

// SameModel is the handoff-compaction plugin's sameModel (src/model-switch.ts):
// two ids name one model when they are equal once a trailing bracketed marker
// and a -YYYYMMDD snapshot date are dropped. It stays apart from the context
// catalog's key, which keeps the date and drops -fast.
func SameModel(a, b string) bool {
	bare := func(id string) string {
		id, _ = SplitMarker(id)
		return snapshotDate.ReplaceAllString(id, "")
	}
	return bare(a) == bare(b)
}
