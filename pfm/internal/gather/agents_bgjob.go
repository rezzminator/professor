package gather

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// claudeProcessRecord is the part of Claude Code's per-process record,
// <config>/sessions/<pid>.json, that names a daemon job's session.
type claudeProcessRecord struct {
	PID       int    `json:"pid"`
	SessionID string `json:"sessionId"`
	Kind      string `json:"kind"`
	ProcStart string `json:"procStart"`
}

// backgroundJob is the one rule for "this process is a Claude background
// agent". The record must be this very process — its pid, and its start
// time when both sides know one, so a record left behind by an earlier
// process under a recycled pid is never believed — and must say "bg": an
// interactive record's session is already carried by its pane's crumb.
func (record claudeProcessRecord) backgroundJob(pid int, startTime uint64) bool {
	return record.PID == pid && record.Kind == "bg" && pfmengine.IsUUID(record.SessionID) &&
		(record.ProcStart == "" || startTime == 0 || record.ProcStart == strconv.FormatUint(startTime, 10))
}

// RunsBackgroundJob reports whether a running Claude background agent of
// configDir holds session. A record that could not be read is an error unless
// another one answers.
func RunsBackgroundJob(proc ProcFS, configDir, session string) (bool, error) {
	entries, err := os.ReadDir(filepath.Join(configDir, "sessions"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("list claude process records: %w", err)
	}
	var unread []error
	for _, entry := range entries {
		word, isRecord := strings.CutSuffix(entry.Name(), ".json")
		pid, err := strconv.Atoi(word)
		if !isRecord || err != nil {
			continue
		}
		record, err := readClaudeProcessRecord(configDir, pid)
		if err != nil {
			unread = append(unread, err)
		}
		if record.SessionID != session {
			continue
		}
		stat, err := proc.Stat(pid)
		switch {
		case errors.Is(err, fs.ErrNotExist): // it ended and left its record
		case err != nil:
			unread = append(unread, fmt.Errorf("read claude process %d: %w", pid, err))
		case record.backgroundJob(pid, stat.StartTime):
			return true, nil
		}
	}
	return false, errors.Join(unread...)
}

// readClaudeProcessRecord reads the record of the Claude process pid. A
// missing one is empty — a process may be too young to have it — but one that
// exists and cannot be read is a failure to look, an error naming it.
func readClaudeProcessRecord(configDir string, pid int) (claudeProcessRecord, error) {
	path := filepath.Join(configDir, "sessions", strconv.Itoa(pid)+".json")
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return claudeProcessRecord{}, nil
	}
	if err != nil {
		return claudeProcessRecord{}, fmt.Errorf(
			"claude process record %s unreadable; a daemon job there may be missing: %w", path, err,
		)
	}
	var record claudeProcessRecord
	if err := json.Unmarshal(content, &record); err != nil {
		return claudeProcessRecord{}, fmt.Errorf(
			"claude process record %s malformed; a daemon job there may be missing: %w", path, err,
		)
	}
	return record, nil
}
