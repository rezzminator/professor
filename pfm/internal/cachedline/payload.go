package cachedline

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Key names a chat's paced files: the first 16 bytes of the SHA-256 of its
// session_id (else its transcript_path) and every render input stdin does not
// carry, hex. The worker keeps its spawner's environment, so those are part of
// the key: COLUMNS (a resized terminal), the Claude config directory (a chat
// resumed on another account) and the pane (a chat resumed in another tmux
// server or Herdr pane, whose crumb an old worker misfiles). A payload naming
// neither, or not JSON, has no key: it renders inline.
func Key(raw []byte, env paths.Env) string {
	var chat struct {
		SessionID      string `json:"session_id"`
		TranscriptPath string `json:"transcript_path"`
	}
	if json.Unmarshal(raw, &chat) != nil {
		return ""
	}
	id := cmp.Or(chat.SessionID, chat.TranscriptPath)
	if id == "" {
		return ""
	}
	pane := paths.PaneOf(env.Get)
	digest := sha256.Sum256([]byte(strings.Join([]string{
		id, env.Get("COLUMNS"), env.Get(pfmengine.MustLookup(pfmengine.Claude).HomeEnv),
		pane.TMUX, pane.TMUXPane, pane.HerdrSocket, pane.HerdrPane,
	}, "\x00")))
	return hex.EncodeToString(digest[:16])
}

// SessionRecord is the model id and effort level Claude Code reported for a
// session; either is "" when it reported none.
type SessionRecord struct {
	Level string `json:"level"`
	Model string `json:"model"`
}

// Encoded is the record as its file holds it.
func (record SessionRecord) Encoded() ([]byte, error) {
	encoded, err := json.Marshal(record)
	if err != nil {
		return nil, fmt.Errorf("encode session record: %w", err)
	}
	return append(encoded, '\n'), nil
}

// SessionRecordPath is the file sessionID's record is kept in.
func SessionRecordPath(sidDir, sessionID string) string {
	return filepath.Join(sidDir, paths.SIDEffortPrefix+sessionID)
}

// SessionOf is the session a payload names and what it says to record of it;
// "" when it names none or is not JSON.
func SessionOf(raw []byte) (string, SessionRecord) {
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
		return "", SessionRecord{} // the render reports malformed input itself
	}
	return SessionID(sample.SessionID, sample.TranscriptPath), SessionRecord{
		Level: strings.TrimSpace(sample.Effort.Level),
		Model: strings.TrimSpace(sample.Model.ID),
	}
}

// SessionID is the payload's session: its session_id, else the transcript
// file's base name without its extension; "" when it names neither.
func SessionID(sessionID, transcriptPath string) string {
	if sessionID = strings.TrimSpace(sessionID); sessionID != "" || transcriptPath == "" {
		return sessionID
	}
	return strings.TrimSuffix(filepath.Base(transcriptPath), filepath.Ext(transcriptPath))
}
