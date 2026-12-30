package tokens

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// ompFile is one session file and its header.
type ompFile struct {
	path string
	head transcript.OMPHead
	sub  bool // a sub-agent's
}

// ompFiles lists every session file written inside the window, sub-agents'
// included, by when the session began: a fork comes after its source.
func (a *auditor) ompFiles() []ompFile {
	var files []ompFile
	fail := func(err error) { a.scan.readErrors = append(a.scan.readErrors, err.Error()) }
	add := func(path string, sub bool) {
		info, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return // gone since it was listed
		}
		if err != nil {
			fail(err)
			return
		}
		if mtimeMs(info.ModTime()) < a.since {
			a.scan.skippedOld++
			return
		}
		head, err := transcript.ReadOMPHead(path)
		if err != nil {
			fail(err)
			return
		}
		files = append(files, ompFile{path: path, head: head, sub: sub})
	}
	chats, errs := transcript.OMPSessions(a.ompRoots)
	for _, chat := range chats {
		add(chat, false)
		agents, agentErrs := transcript.OMPSubagents(chat)
		errs = append(errs, agentErrs...)
		for _, agent := range agents {
			add(agent, true)
		}
	}
	for _, err := range errs {
		fail(err)
	}
	slices.SortStableFunc(files, func(left, right ompFile) int {
		return cmp.Compare(left.head.Timestamp, right.head.Timestamp)
	})
	return files
}
