package paths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// handoffCompactionStateDir is where the handoff-compaction plugin keeps every
// session's folder, under the home (STATE_DIR in the plugin's src/disk.ts).
const handoffCompactionStateDir = ".local/state/handoff-compaction"

// handoffCompactionUnsafe is what the plugin's `segment` rewrites: a run of
// characters outside [A-Za-z0-9._-] becomes one `-`.
var handoffCompactionUnsafe = lazyregexp.MustCompile(`[^A-Za-z0-9._-]+`)

// handoffCompactionSegment is the plugin's `segment`: a name safe as one path
// segment, leading dots dropped, "unknown" when nothing is left.
func handoffCompactionSegment(name string) string {
	name = strings.TrimLeft(handoffCompactionUnsafe.ReplaceAllString(name, "-"), ".")
	if name == "" {
		return "unknown"
	}
	return name
}

// HandoffCompactionStateFile is the handoff-compaction plugin's state file for
// one session (partyRoot in its src/disk.ts):
// {home}/.local/state/handoff-compaction/{project}/{session}/. Its state.json
// holds the model switch under the `modelSwitch` key; a plugin build before
// v2.14.0 kept it in model-switch.json, which is the candidate (legacy true)
// only where the folder has no state.json. The plugin names {project} from the
// session's root as it stood when the plugin loaded, which a status-line
// payload cannot tell, so the session's folder is looked up under every
// project folder and the most recently modified candidate wins. "" with no
// error means no such file; a folder that cannot be read is an error.
func HandoffCompactionStateFile(home, sessionID string) (path string, legacy bool, err error) {
	if sessionID == "" {
		return "", false, errors.New("handoff-compaction state file: empty session id")
	}
	if home == "" {
		return "", false, errors.New("handoff-compaction state file: the home directory is unknown")
	}
	root := filepath.Join(home, filepath.FromSlash(handoffCompactionStateDir))
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("handoff-compaction state file: %w", err)
	}
	session := handoffCompactionSegment(sessionID)
	newestTime := int64(0)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		folder := filepath.Join(root, entry.Name(), session)
		candidate, candidateLegacy := filepath.Join(folder, "state.json"), false
		info, err := os.Stat(candidate)
		if errors.Is(err, os.ErrNotExist) {
			candidate, candidateLegacy = filepath.Join(folder, "model-switch.json"), true
			info, err = os.Stat(candidate)
		}
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", false, fmt.Errorf("handoff-compaction state file: %w", err)
		}
		if stamp := info.ModTime().UnixNano(); path == "" || stamp > newestTime {
			path, legacy, newestTime = candidate, candidateLegacy, stamp
		}
	}
	return path, legacy, nil
}
