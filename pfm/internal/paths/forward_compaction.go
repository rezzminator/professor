package paths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// forwardCompactionStateDir is where the forward-compaction plugin keeps every
// session's folder, under the home (STATE_DIR in the plugin's src/disk.ts).
const forwardCompactionStateDir = ".local/state/forward-compaction"

// forwardCompactionUnsafe is what the plugin's `segment` rewrites: a run of
// characters outside [A-Za-z0-9._-] becomes one `-`.
var forwardCompactionUnsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// forwardCompactionSegment is the plugin's `segment`: a name safe as one path
// segment, leading dots dropped, "unknown" when nothing is left.
func forwardCompactionSegment(name string) string {
	name = strings.TrimLeft(forwardCompactionUnsafe.ReplaceAllString(name, "-"), ".")
	if name == "" {
		return "unknown"
	}
	return name
}

// ForwardCompactionModelSwitchFile is the forward-compaction plugin's
// model-switch.json for one session (partyRoot in its src/disk.ts):
// {home}/.local/state/forward-compaction/{project}/{session}/. The plugin names
// {project} from the session's root as it stood when the plugin loaded, which a
// status-line payload cannot tell, so the session's folder is looked up under
// every project folder and the most recently modified file wins. "" with no
// error means no such file; a folder that cannot be read is an error.
func ForwardCompactionModelSwitchFile(home, sessionID string) (string, error) {
	if sessionID == "" {
		return "", errors.New("forward-compaction model switch file: empty session id")
	}
	if home == "" {
		return "", errors.New("forward-compaction model switch file: the home directory is unknown")
	}
	root := filepath.Join(home, filepath.FromSlash(forwardCompactionStateDir))
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("forward-compaction model switch file: %w", err)
	}
	session := forwardCompactionSegment(sessionID)
	newest, newestTime := "", int64(0)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(root, entry.Name(), session, "model-switch.json")
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("forward-compaction model switch file: %w", err)
		}
		if stamp := info.ModTime().UnixNano(); newest == "" || stamp > newestTime {
			newest, newestTime = path, stamp
		}
	}
	return newest, nil
}
