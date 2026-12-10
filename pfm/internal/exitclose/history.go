package exitclose

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// historyFile is Claude Code's prompt history in an account's config dir: one
// JSON line per typed prompt, slash commands included, appended before the
// process exits, from every chat of that account.
const historyFile = "history.jsonl"

// historyTail bounds the read: the file is every chat's and only grows, and a
// session's /exit is among the last lines written before its engine ends.
const historyTail = 1 << 20

// closeDisplays are the typed prompts that end a chat with a full close.
var closeDisplays = map[string]bool{"/exit d": true, "/exit e": true}

// clearCloseDisplays are the typed /clear prompts that end the chat with a
// full close instead of starting its successor.
var clearCloseDisplays = map[string]bool{"/clear d": true, "/clear e": true}

// errNoPrompt is a history tail holding no prompt of the session.
var errNoPrompt = errors.New("no prompt of the session in the history tail")

// HistoryAsksClose reports whether the last prompt sessionID typed, read from
// the tail of configDir's history, is `/exit d` or `/exit e` typed at or after
// since; a last prompt typed before since belongs to an earlier run of the
// session and asks nothing. A missing or unreadable file, or a tail without
// the session's prompt, is an error.
func HistoryAsksClose(configDir, sessionID string, since time.Time) (bool, error) {
	return historyTailAsks(filepath.Join(configDir, historyFile), sessionID, since, historyTail, closeDisplays)
}

// HistoryAsksClearClose reports whether the last prompt sessionID typed is
// `/clear d` or `/clear e`. Read for the session a /clear ended, that last
// prompt is the /clear itself: Claude Code appends it before the session ends.
func HistoryAsksClearClose(configDir, sessionID string) (bool, error) {
	return historyTailAsks(
		filepath.Join(configDir, historyFile),
		sessionID,
		time.Time{},
		historyTail,
		clearCloseDisplays,
	)
}

func historyTailAsks(
	path, sessionID string,
	since time.Time,
	tail int64,
	displays map[string]bool,
) (closes bool, returnErr error) {
	if sessionID == "" {
		return false, fmt.Errorf("read prompt history %s: no session id", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return false, fmt.Errorf("open prompt history: %w", err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close prompt history %s: %w", path, err))
		}
	}()
	info, err := file.Stat()
	if err != nil {
		return false, fmt.Errorf("stat prompt history %s: %w", path, err)
	}
	start := max(0, info.Size()-tail)
	window := make([]byte, info.Size()-start)
	if _, err := file.ReadAt(window, start); err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read prompt history %s: %w", path, err)
	}
	if start > 0 {
		// The window opens inside a line: only what follows its first newline is whole.
		_, window, _ = bytes.Cut(window, []byte("\n"))
	}
	lines := bytes.Split(window, []byte("\n"))
	for index := len(lines) - 1; index >= 0; index-- {
		var entry struct {
			Display   string `json:"display"`
			SessionID string `json:"sessionId"`
			Timestamp int64  `json:"timestamp"` // Unix milliseconds
		}
		// A line that does not parse is empty, or torn by another chat still appending it.
		if json.Unmarshal(lines[index], &entry) != nil || entry.SessionID != sessionID {
			continue
		}
		if !since.IsZero() && entry.Timestamp < since.UnixMilli() {
			return false, nil
		}
		return displays[strings.TrimSpace(entry.Display)], nil
	}
	return false, fmt.Errorf("%w %s: last %d bytes of %s", errNoPrompt, sessionID, tail, path)
}
