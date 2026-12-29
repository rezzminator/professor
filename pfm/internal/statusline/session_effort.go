package statusline

import (
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/cachedline"
	"github.com/rezzminator/professor/pfm/internal/sessiontier"
)

// RecordSession persists what the main statusline payload says about its
// session, for the picker's rows. Fail-open like the rest of the statusline: a
// record that cannot be written goes to warn and costs the picker that
// session's effort, never the status line.
func RecordSession(raw []byte, sidDir string, warn io.Writer) {
	sessionID, record := cachedline.SessionOf(raw)
	if sessionID == "" {
		return
	}
	if err := sessiontier.WriteRecord(sidDir, sessionID, record); err != nil {
		fmt.Fprintf(warn, "pfm statusline: record session effort (fail-open): %v\n", err)
	}
}

// SessionRecord is the model id and effort level the main statusline last
// recorded for a session; either is "" when the statusline had none to record.
type SessionRecord = sessiontier.Record

// ReadSession reads the record the main statusline left for sessionID, for the
// picker's rows (sessiontier.ReadRecord).
func ReadSession(sidDir, sessionID string) (SessionRecord, error) {
	return sessiontier.ReadRecord(sidDir, sessionID)
}
