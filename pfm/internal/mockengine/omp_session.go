package mockengine

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"uuid"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// ompSession is one omp session and its file. Like omp, it holds its records
// until the first assistant message and writes the file then.
type ompSession struct {
	seat                      *seat
	proc                      *process
	call                      ompInvocation
	id, path, provider, model string
	title                     string
	leaf                      any // the active leaf's id, nil before the first entry
	written                   bool
	held                      []map[string]any
	replied                   bool
}

// ompAgentDir is where omp keeps its sessions: its home variable, else the descriptor's default root.
func ompAgentDir(proc *process) string {
	descriptor := pfmengine.MustLookup(pfmengine.OMP)
	return cmp.Or(proc.env(descriptor.HomeEnv), descriptor.DefaultRoots(proc.env("HOME"))[0])
}

// ompProjectDir is the directory name omp gives a working directory: relative
// to the home, then to the temporary directory, else whole between dashes.
func ompProjectDir(proc *process, cwd string) string {
	resolve := func(path string) string {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			return resolved
		}
		return path
	}
	cwd = resolve(cwd)
	dashed := func(path string) string { return strings.ReplaceAll(path, string(filepath.Separator), "-") }
	for _, base := range []struct{ dir, prefix string }{
		{proc.env("HOME"), "-"}, {cmp.Or(proc.env("TMPDIR"), paths.SystemTempDir()), "-tmp-"},
	} {
		relative, err := filepath.Rel(resolve(base.dir), cwd)
		if base.dir != "" && err == nil && filepath.IsLocal(relative) {
			return base.prefix + dashed(strings.TrimPrefix(relative, "."))
		}
	}
	return "--" + dashed(strings.Trim(cwd, "/")) + "--"
}

func newOMPSession(proc *process, call ompInvocation) (session *ompSession, resumed bool, err error) {
	session = &ompSession{proc: proc, call: call, provider: fixtureProvider, model: proc.script.Model}
	if call.model != "" {
		session.model = call.model
		if provider, model, found := strings.Cut(call.model, "/"); found {
			session.provider, session.model = provider, model
		}
	}
	wanted := cmp.Or(call.resume, call.fork)
	switch {
	case wanted != "":
		source, err := ompSessionNamed(proc, wanted)
		if err != nil {
			return nil, false, err
		}
		if source == "" {
			return nil, false, fmt.Errorf("no omp session %s", wanted)
		}
		if err := session.load(source); err != nil {
			return nil, false, err
		}
		if call.fork == "" {
			return session, true, nil
		}
		err = session.forkFrom(source)
		return session, true, err
	case call.sessionID != "":
		source, err := ompSessionNamed(proc, call.sessionID)
		if err != nil {
			return nil, false, err
		}
		if source != "" {
			err = session.load(source)
			return session, true, err
		}
	}
	session.begin(cmp.Or(call.sessionID, proc.script.SessionID))
	return session, false, nil
}

// begin gives the session an identity of its own; an empty id is a fresh UUID.
func (session *ompSession) begin(id string) {
	now := time.Now()
	session.id = id
	if session.id == "" {
		session.id = uuid.NewV7().String()
	}
	dir := session.call.sessionDir
	if dir == "" {
		dir = filepath.Join(
			pfmengine.OMPSessionsRoot(ompAgentDir(session.proc)), ompProjectDir(session.proc, session.proc.cwd))
	}
	stamped := strings.NewReplacer(":", "-", ".", "-").Replace(stamp(now))
	session.path, session.written, session.leaf = filepath.Join(dir, stamped+"_"+session.id+".jsonl"), false, nil
	session.held = []map[string]any{{
		keyType: transcript.OMPSession, "version": 3, "id": session.id, "timestamp": stamp(now),
		keyCWD: session.proc.cwd,
	}}
	if model := session.call.model; model != "" {
		session.put(
			map[string]any{keyType: transcript.OMPModelChange, keyModel: session.provider + "/" + session.model},
		)
	}
	if level := session.call.thinking; level != "" {
		session.put(map[string]any{keyType: transcript.OMPThinkingChange, "thinkingLevel": level, "configured": level})
	}
}

// ompSessionNamed is the file a session argument names: a path, or the one chat
// whose id starts with it; "" when none does.
func ompSessionNamed(proc *process, wanted string) (string, error) {
	if strings.ContainsRune(wanted, filepath.Separator) {
		if _, err := os.Stat(wanted); err != nil {
			return "", fmt.Errorf("open omp session: %w", err)
		}
		return wanted, nil
	}
	files, errs := transcript.OMPSessions([]string{ompAgentDir(proc)})
	if err := errors.Join(errs...); err != nil {
		return "", err
	}
	found := ""
	for _, file := range files {
		if id, ok := pfmengine.OMPFileID(file); ok && strings.HasPrefix(id, strings.ToLower(wanted)) {
			if found != "" {
				return "", fmt.Errorf("omp session %s is ambiguous", wanted)
			}
			found = file
		}
	}
	return found, nil
}

// load opens the session at path: its identity, its title and its active leaf.
func (session *ompSession) load(path string) error {
	head, err := transcript.ReadOMPHead(path)
	if err != nil {
		return err
	}
	session.id, session.path, session.title = head.ID, path, head.Title
	session.written, session.replied = true, true
	_, _, err = transcript.ReadLines(path, 0, func(line []byte, _ bool) {
		record, _ := transcript.DecodeOMPRecord(line)
		if node, inTree := record.Node(); inTree {
			session.leaf = node.Leaf
		}
	})
	return err
}

// forkFrom copies the loaded session into a new one, its entries under their own ids.
func (session *ompSession) forkFrom(source string) error {
	var entries []map[string]any
	var decodeErr error
	_, _, err := transcript.ReadLines(source, 0, func(line []byte, _ bool) {
		var entry map[string]any
		if err := json.Unmarshal(line, &entry); err != nil {
			decodeErr = errors.Join(decodeErr, err)
			return
		}
		if entry[keyType] != transcript.OMPTitle && entry[keyType] != transcript.OMPSession {
			entries = append(entries, entry)
		}
	})
	if err := errors.Join(err, decodeErr); err != nil {
		return fmt.Errorf("copy omp session %s: %w", source, err)
	}
	leaf := session.leaf
	session.begin(session.proc.script.SessionID)
	session.held[0]["parentSession"], session.held[0]["forkTrigger"] = source, "fork"
	session.held, session.leaf = append(session.held[:1], entries...), leaf
	return session.flush()
}
