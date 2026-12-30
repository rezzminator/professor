package engine

import (
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// Where omp keeps a chat: {agent dir}/sessions/{encoded cwd}/{timestamp}_{session id}.jsonl.

var ompFileName = lazyregexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}-\d{3}Z_(.+)\.jsonl$`)

// OMPSessionsRoot is the directory of an omp agent directory that holds its chats.
func OMPSessionsRoot(root string) string { return filepath.Join(root, "sessions") }

// OMPFileID is the session id an omp session file's name carries.
func OMPFileID(path string) (id string, ok bool) {
	match := ompFileName.FindStringSubmatch(filepath.Base(path))
	if match == nil {
		return "", false
	}
	return match[1], true
}
