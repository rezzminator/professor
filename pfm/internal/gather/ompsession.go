package gather

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// OMPSession is the subset of an indexed omp chat the live-pane detector
// needs, mapped from the store's rows by fleet.
type OMPSession struct {
	ID   string
	Path string
}

// ompNames turns what a process shows of its session, a file or an argument, into the session's id.
type ompNames struct {
	roots []string
	// sessionRoots are the directories holding the roots' chats, as configured and as the kernel spells them.
	sessionRoots []string
	byFile       map[string]string // indexed id by file name, which carries a timestamp and an id
	ids          []string
}

func newOMPNames(roots []string, sessions []OMPSession) ompNames {
	names := ompNames{roots: roots, byFile: make(map[string]string, len(sessions))}
	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		directory := pfmengine.OMPSessionsRoot(root)
		names.sessionRoots = append(names.sessionRoots, directory)
		if resolved, err := filepath.EvalSymlinks(directory); err == nil && resolved != directory {
			names.sessionRoots = append(names.sessionRoots, resolved)
		}
	}
	for _, session := range sessions {
		names.byFile[filepath.Base(session.Path)] = session.ID
		names.ids = append(names.ids, session.ID)
	}
	return names
}

// identify names the session the omp process pid shows on tty, strongest
// evidence first: the one chat file it holds open, the note omp keeps per
// terminal of the session on it, written since the process began, and last the
// session its arguments name, which /new or /resume leaves behind. A rung that
// names none, or more than one, leaves the answer to the next; err joins the
// rungs that could not look.
func (names ompNames) identify(proc ProcFS, pid int, argv []string, tty string) (id string, err error) {
	links, heldErr := proc.FDLinks(pid)
	if heldErr != nil {
		heldErr = fmt.Errorf("read omp descriptors: %w", heldErr)
	}
	id, noteErr := names.shown(proc, pid, links, tty)
	if id != "" {
		return id, nil
	}
	return names.argument(argv), errors.Join(heldErr, noteErr)
}

// shown is identify without the arguments: what the process says of the session it shows now.
func (names ompNames) shown(proc ProcFS, pid int, links []FDLink, tty string) (string, error) {
	if id := names.held(links); id != "" {
		return id, nil
	}
	return names.terminalNote(tty, processBirth(proc, pid))
}

// ShownOMPSession is the session the omp process pid shows now, for a caller with no pane to ask: links are its
// open files, whose standard input names its terminal. The arguments it was started with never count, since /new
// leaves them behind. "" is a process that names none; err says what could not be looked at.
func ShownOMPSession(proc ProcFS, roots []string, pid int, links []FDLink) (string, error) {
	tty := ""
	for _, link := range links {
		if link.FD == 0 {
			tty = link.Target
		}
	}
	return newOMPNames(roots, nil).shown(proc, pid, links, tty)
}

// held is the session of the one chat file among links. omp holds the files of
// its sub-agents open too: those lie deeper, and are no chat.
func (names ompNames) held(links []FDLink) string {
	found := ""
	for _, link := range links {
		id := names.ofFile(link.Target)
		if id == "" || id == found {
			continue
		}
		if found != "" {
			return ""
		}
		found = id
	}
	return found
}

// ofFile is the session of a chat's file under one of the roots, else "".
func (names ompNames) ofFile(path string) string {
	path = filepath.Clean(path)
	if !slices.Contains(names.sessionRoots, filepath.Dir(filepath.Dir(path))) {
		return ""
	}
	return names.ofName(filepath.Base(path))
}

func (names ompNames) ofName(name string) string {
	if id, indexed := names.byFile[name]; indexed {
		return id
	}
	id, _ := pfmengine.OMPFileID(name)
	return id
}

// ompTerminalNotes is the directory of an agent directory where omp notes, per
// terminal, the working directory and, on the second line, the file of the
// session last opened there.
const ompTerminalNotes = "terminal-sessions"

// terminalNote is the session noted for tty by the process begun at birth. An
// older note is an earlier omp's on the same terminal; with no birth to
// compare, none is believed.
func (names ompNames) terminalNote(tty string, birth int64) (string, error) {
	device, ok := strings.CutPrefix(tty, "/dev/")
	if !ok || birth <= 0 {
		return "", nil
	}
	var errs []error
	for _, root := range names.roots {
		path := filepath.Join(root, ompTerminalNotes, strings.ReplaceAll(device, "/", "-"))
		info, err := os.Stat(path)
		if err == nil && info.ModTime().Unix() < birth {
			continue
		}
		var note []byte
		if err == nil {
			note, err = os.ReadFile(path)
		}
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("read omp's terminal note: %w", err))
			continue
		}
		if lines := strings.Split(string(note), "\n"); len(lines) > 1 {
			if id := names.ofFile(strings.TrimSpace(lines[1])); id != "" {
				return id, nil
			}
		}
	}
	return "", errors.Join(errs...)
}

// argument is the session argv opens: the id a launch gave it, else the one it
// resumes. --fork names the session it copies, never its own.
func (names ompNames) argument(argv []string) string {
	resumed := ""
	for index := 1; index < len(argv); index++ {
		if argv[index] == "--" {
			break
		}
		flag, value, joined := strings.Cut(argv[index], "=")
		if !joined && index+1 < len(argv) {
			value = argv[index+1]
		}
		switch flag {
		case "--session-id":
			if pfmengine.IsUUID(value) {
				return value
			}
		case "--resume", "-r", "--session", "--restore":
			resumed = names.resumed(value)
		}
	}
	return resumed
}

// resumed is the session a resume argument names: a file, a whole id, or the
// start of exactly one indexed id.
func (names ompNames) resumed(value string) string {
	switch {
	case value == "" || strings.HasPrefix(value, "-"):
		return ""
	case strings.Contains(value, "/") || strings.HasSuffix(value, ".jsonl"):
		return names.ofName(filepath.Base(value))
	case pfmengine.IsUUID(value):
		return strings.ToLower(value)
	}
	found := ""
	for _, id := range names.ids {
		if !strings.HasPrefix(strings.ToLower(id), strings.ToLower(value)) {
			continue
		}
		if found != "" {
			return ""
		}
		found = id
	}
	return found
}
