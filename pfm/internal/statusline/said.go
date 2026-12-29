package statusline

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/cachedline"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// transcriptGrace is how long a started agent may have no transcript yet.
const transcriptGrace = time.Minute

// agentWarning is a cause the agent scan met; id is the agent whose transcript did not read, "" for the
// tree's own.
type agentWarning struct {
	id    string
	cause error
}

// saidOnce reports whether no render has said the line key names, marking it said with a file beside the
// paced renders: every draw is a process of its own. A draw that finds the mark refreshes it, so the
// pruner keeps it while the line is still due. A mark that cannot be kept is warned and the line is said.
func saidOnce(runtime Runtime, key ...string) bool {
	dir, err := cachedline.Dir(runtime.CacheDir)
	if err != nil {
		fmt.Fprintf(runtime.Warn, "statusline: mark a warning said: %v\n", err)
		return true
	}
	digest := sha256.Sum256([]byte(strings.Join(key, "\x00")))
	path := filepath.Join(dir, "said-"+hex.EncodeToString(digest[:16]))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	switch {
	case err == nil:
		if err := file.Close(); err != nil {
			fmt.Fprintf(runtime.Warn, "statusline: mark a warning said: %v\n", err)
		}
		return true
	case errors.Is(err, fs.ErrExist):
		now := runtime.now()
		if err := os.Chtimes(path, now, now); err != nil {
			fmt.Fprintf(runtime.Warn, "statusline: keep the mark of a warning said: %v\n", err)
		}
		return false
	default:
		fmt.Fprintf(runtime.Warn, "statusline: mark a warning said: %v\n", err)
		return true
	}
}

// agentWarningDue reports whether agent id's cause is to be warned. A transcript that is not there is
// none while the agent is young (its meta file under transcriptGrace old), then said once per session.
func agentWarningDue(runtime Runtime, sessionID, sessionTranscript, id string, cause error) bool {
	if id == "" || !errors.Is(cause, fs.ErrNotExist) {
		return true
	}
	meta := transcript.SubagentMetaPath(transcript.SubagentTranscript(transcript.SubagentsDir(sessionTranscript), id))
	if info, err := os.Stat(meta); err == nil && runtime.now().Sub(info.ModTime()) < transcriptGrace {
		return false
	}
	return saidOnce(runtime, "transcript", sessionID, id)
}
