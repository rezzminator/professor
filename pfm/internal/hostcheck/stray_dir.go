package hostcheck

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/config"
)

func strayDir(env Env) ([]Row, error) {
	var rows []Row
	for _, name := range []string{".git", ".codex", ".agents"} {
		path := filepath.Join(filepath.Dir(config.DefaultAccountDir(env.Home, 1)), name)
		info := inspectPath(&rows, "stray-dir", path)
		if info == nil {
			continue
		}
		problem, fix := "not a directory", "inspect, then rm -r "+path
		if info.IsDir() {
			before := len(rows)
			entries := readDir(&rows, "stray-dir", path)
			if len(rows) != before {
				continue
			}
			problem = fmt.Sprintf("stray dir holds %d entries", len(entries))
			if len(entries) == 0 {
				problem, fix = "empty stray dir", "rmdir "+path
			}
		}
		rows = append(rows, Row{Warn, "stray-dir", path, problem, fix})
	}
	return rows, nil
}

// strayStateEntries are the Claude state files a launch with the wrong config
// dir writes: their rows name when the file was born.
var strayStateEntries = []string{".claude.json", ".claude.json.backup", "backups"}

// strayBirth names when a stray Claude state file was born: its mtime and the
// firstStartTime it records, or for a dir (backups) its newest file's. A value
// it cannot read says why, never blank.
func strayBirth(path string, info os.FileInfo) string {
	if !info.IsDir() {
		return fileBirth(path, info)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return "contents unreadable: " + err.Error()
	}
	var newest os.FileInfo
	for _, entry := range entries {
		entryInfo, err := entry.Info()
		if err != nil {
			return "contents unreadable: " + err.Error()
		}
		if entryInfo.Mode().IsRegular() && (newest == nil || entryInfo.ModTime().After(newest.ModTime())) {
			newest = entryInfo
		}
	}
	if newest == nil {
		return "holds no file"
	}
	return "newest " + newest.Name() + ": " + fileBirth(filepath.Join(path, newest.Name()), newest)
}

func fileBirth(path string, info os.FileInfo) string {
	return "mtime " + info.ModTime().UTC().Format(time.RFC3339) + ", firstStartTime " + firstStartTime(path)
}

// firstStartTime is the firstStartTime Claude recorded in a state file, or
// why there is none to show.
func firstStartTime(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "unreadable: " + err.Error()
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(raw, &document); err != nil {
		return "unreadable: not JSON (" + err.Error() + ")"
	}
	value, found := document["firstStartTime"]
	if !found {
		return "absent"
	}
	var text string
	if err := json.Unmarshal(value, &text); err != nil {
		return "not a string: " + string(value)
	}
	return text
}

// strayAsideDir is the timestamped directory one doctor run's move-aside
// fixes file stray Claude state under, each at its path below home: nothing
// is deleted, and the operator compares or restores it from there.
func strayAsideDir(env Env) string {
	return filepath.Join(
		env.Home, ".local", "state", "pfm", "stray-claude-state", env.Now.UTC().Format("20060102-150405"),
	)
}

// moveAsideFix moves path into the run's aside dir, refusing to land on
// anything already there.
func moveAsideFix(env Env, path string) string {
	relative, err := filepath.Rel(env.Home, path)
	if err != nil || strings.HasPrefix(relative, "..") {
		relative = strings.TrimPrefix(filepath.Clean(path), string(filepath.Separator))
	}
	target := filepath.Join(strayAsideDir(env), relative)
	return "mkdir -m 700 -p " + filepath.Dir(target) + " && [ ! -e " + target + " ] && mv " + path + " " + target +
		"  # moved aside, never deleted"
}
