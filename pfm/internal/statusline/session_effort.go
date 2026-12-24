package statusline

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/sessiontier"
)

// RecordSession persists what the main statusline payload says about its
// session, for the picker's rows. Fail-open like the rest of the statusline: a
// record that cannot be written goes to warn and costs the picker that
// session's effort, never the status line.
func RecordSession(raw []byte, sidDir string, warn io.Writer) {
	var sample struct {
		SessionID      string `json:"session_id"`
		TranscriptPath string `json:"transcript_path"`
		Model          struct {
			ID string `json:"id"`
		} `json:"model"`
		Effort struct {
			Level string `json:"level"`
		} `json:"effort"`
	}
	if err := json.Unmarshal(raw, &sample); err != nil {
		return // Render reports malformed input itself
	}
	sessionID := sessionIDOf(sample.SessionID, sample.TranscriptPath)
	if sessionID == "" {
		return
	}
	record := sessiontier.Record{
		Level: strings.TrimSpace(sample.Effort.Level),
		Model: strings.TrimSpace(sample.Model.ID),
	}
	if err := sessiontier.WriteRecord(sidDir, sessionID, record); err != nil {
		fmt.Fprintf(warn, "pfm statusline: record session effort (fail-open): %v\n", err)
	}
}

// sessionIDOf is the payload's session: its session_id, else the transcript
// file's base name without its extension; "" when it names neither.
func sessionIDOf(sessionID, transcriptPath string) string {
	if sessionID = strings.TrimSpace(sessionID); sessionID != "" || transcriptPath == "" {
		return sessionID
	}
	return strings.TrimSuffix(filepath.Base(transcriptPath), filepath.Ext(transcriptPath))
}

// SessionRecord is the model id and effort level the main statusline last
// recorded for a session; either is "" when the statusline had none to record.
type SessionRecord = sessiontier.Record

// ReadSession reads the record the main statusline left for sessionID, for the
// picker's rows (sessiontier.ReadRecord).
func ReadSession(sidDir, sessionID string) (SessionRecord, error) {
	return sessiontier.ReadRecord(sidDir, sessionID)
}
