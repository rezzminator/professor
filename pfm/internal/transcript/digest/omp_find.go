package digest

import (
	"errors"
	"io/fs"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// ompChat is one chat of an omp root: its file and the id its name carries, or its header when the name carries none.
type ompChat struct {
	path string
	head transcript.OMPHead
}

// ompIDHits lists the omp chats whose session id starts with id.
func (finder *resolver) ompIDHits(id string) (hits []string, failed []error) {
	files, failed := transcript.OMPSessions(finder.env.OMPRoots)
	for _, path := range files {
		named, ok := pfmengine.OMPFileID(path)
		if !ok {
			head, err := readOMPChat(path)
			if err != nil {
				failed = append(failed, err)
			}
			named = head.ID
		}
		if named != "" && strings.HasPrefix(named, id) {
			hits = append(hits, path)
		}
	}
	return hits, failed
}

// ompChats reads the head of every omp chat; a place that could not be read is one of failed.
func (finder *resolver) ompChats() (chats []ompChat, failed []error) {
	files, failed := transcript.OMPSessions(finder.env.OMPRoots)
	for _, path := range files {
		head, err := readOMPChat(path)
		if err != nil {
			failed = append(failed, err)
		} else if head.ID != "" {
			chats = append(chats, ompChat{path: path, head: head})
		}
	}
	return chats, failed
}

// readOMPChat is a listed file's head: the zero head for a file that is no session or is gone since it was listed.
func readOMPChat(path string) (transcript.OMPHead, error) {
	head, err := transcript.ReadOMPHead(path)
	if errors.Is(err, transcript.ErrNoOMPSession) || errors.Is(err, fs.ErrNotExist) {
		return transcript.OMPHead{}, nil
	}
	return head, err
}
