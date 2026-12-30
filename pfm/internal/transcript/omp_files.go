package transcript

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// OMPHead is what the first lines of an omp session file say about it.
type OMPHead struct {
	ID, Title, CWD, Timestamp  string
	ParentSession, ForkTrigger string
	// UserTitle says a person chose the title.
	UserTitle bool
}

// ErrNoOMPSession is a file that does not open with an omp session header.
var ErrNoOMPSession = errors.New("no omp session header")

// ompHeadMax is how far omp itself reads for a header.
const ompHeadMax = 1 << 20

// ReadOMPHead reads path's title slot and header, never its entries. The slot
// holds the current title; a file older than it has its title in the header.
func ReadOMPHead(path string) (head OMPHead, returnErr error) {
	file, err := os.Open(path)
	if err != nil {
		return OMPHead{}, fmt.Errorf("open omp session: %w", err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close omp session %s: %w", path, err))
		}
	}()
	reader := bufio.NewReaderSize(io.LimitReader(file, ompHeadMax), 4<<10)
	var slot OMPRecord
	for {
		line, readErr := reader.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return OMPHead{}, fmt.Errorf("read omp session %s: %w", path, readErr)
		}
		if len(bytes.TrimSpace(line)) != 0 {
			record, _ := DecodeOMPRecord(line)
			switch {
			case record.Type == OMPTitle:
				slot = record
			case record.Type == OMPSession && record.ID != "":
				return record.Head(&slot), nil
			default:
				return OMPHead{}, fmt.Errorf("%w in %s", ErrNoOMPSession, path)
			}
		}
		if readErr != nil {
			return OMPHead{}, fmt.Errorf("%w in %s", ErrNoOMPSession, path)
		}
	}
}

// Head is the header record's OMPHead under the title slot, the zero record for a file without one.
func (record *OMPRecord) Head(slot *OMPRecord) OMPHead {
	title, source := slot.Title, slot.Source
	if title == "" {
		title, source = record.Title, record.TitleSource
	}
	return OMPHead{
		ID: record.ID, Title: title, CWD: record.CWD, Timestamp: record.Timestamp,
		ParentSession: record.ParentSession, ForkTrigger: record.ForkTrigger,
		UserTitle: title != "" && source == RoleUser,
	}
}

// OMPSessions lists the chats of each omp agent directory, roots in order and
// names sorted: the .jsonl files one directory below its sessions directory. A
// sub-agent's file lies deeper and is no chat. Accounts that share their chats
// link to one sessions directory, listed once, under the first root that names
// it. errs as FindSessions.
func OMPSessions(roots []string) (found []string, errs []error) {
	listed := make(map[string]bool, len(roots))
	for _, root := range roots {
		sessions := pfmengine.OMPSessionsRoot(root)
		physical := paths.PhysicalPath(sessions)
		if listed[physical] {
			continue
		}
		listed[physical] = true
		projects, projectErrs := directories(sessions)
		errs = append(errs, projectErrs...)
		for _, project := range projects {
			entries, err := os.ReadDir(project)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("list omp project %s: %w", project, err))
				continue
			}
			for _, entry := range entries {
				name := entry.Name()
				if !entry.IsDir() && strings.HasSuffix(name, transcriptExt) && !strings.HasPrefix(name, ".") {
					found = append(found, filepath.Join(project, name))
				}
			}
		}
	}
	return found, errs
}

// FindOMPSession is the newest chat file (by file name) under roots whose name
// carries the session id; "" when none does. A place it could not read is an
// error only while no file was found.
func FindOMPSession(roots []string, id string) (path string, err error) {
	files, errs := OMPSessions(roots)
	for _, file := range files {
		if named, ok := pfmengine.OMPFileID(file); ok && named == id && filepath.Base(file) > filepath.Base(path) {
			path = file
		}
	}
	if path == "" && len(errs) != 0 {
		return "", fmt.Errorf("find omp session %s: %w", id, errors.Join(errs...))
	}
	return path, nil
}

// OMPArtifactsDir is the directory of an omp session file's artifacts.
func OMPArtifactsDir(path string) string { return strings.TrimSuffix(path, transcriptExt) }

// OMPSubagents lists the session files of path's sub-agents, theirs included,
// in walk order: the .jsonl files below its artifacts directory that open with
// a session header. A session without that directory has none; errs as FindSessions.
func OMPSubagents(path string) (found []string, errs []error) {
	folder := OMPArtifactsDir(path)
	_ = filepath.WalkDir(folder, func(file string, entry fs.DirEntry, walkErr error) error {
		switch {
		case errors.Is(walkErr, fs.ErrNotExist):
			return nil
		case walkErr != nil:
			errs = append(errs, fmt.Errorf("list omp artifacts: %w", walkErr))
			return nil
		case entry.IsDir() || !strings.HasSuffix(file, transcriptExt):
			return nil
		}
		switch _, err := ReadOMPHead(file); {
		case err == nil:
			found = append(found, file)
		case !errors.Is(err, ErrNoOMPSession) && !errors.Is(err, fs.ErrNotExist):
			errs = append(errs, err)
		}
		return nil
	})
	return found, errs
}
