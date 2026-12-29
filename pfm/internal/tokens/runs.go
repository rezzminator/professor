package tokens

import (
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unique"

	"github.com/rezzminator/professor/pfm/internal/costledger"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// roots are the transcript roots a scan walks: --root when given (each must
// resolve), else pfm's resolved Claude roots, each resolved and deduplicated.
func (a *auditor) roots() ([]string, error) {
	given := a.opts.roots
	candidates := given
	if len(given) == 0 {
		candidates = a.claudeRoots
	}
	seen, out := map[string]bool{}, []string{}
	for _, candidate := range candidates {
		resolved, err := filepath.Abs(candidate)
		if err == nil {
			resolved, err = filepath.EvalSymlinks(resolved)
		}
		if err != nil {
			if len(given) != 0 {
				return nil, failure("--root %s is not readable: %v", candidate, err)
			}
			continue
		}
		if !seen[resolved] {
			seen[resolved] = true
			out = append(out, resolved)
		}
	}
	if len(out) == 0 {
		return nil, failure("no transcript root found; pass --root DIR")
	}
	return out, nil
}

// ownership is the domain a call's owner is decided in and its transcripts,
// one per session path (a file is the same transcript under every root that
// holds it: the last three path segments name it).
func (a *auditor) ownership() (domain, files []string, err error) {
	if domain, err = a.roots(); err != nil {
		return nil, nil, err
	}
	var all []string
	for _, root := range domain {
		a.walk(root, &all)
	}
	var duplicates int
	files, duplicates = uniqueTranscripts(all)
	a.scan.dupFiles += duplicates
	a.transcripts, _ = uniqueTranscripts(a.transcripts)
	return domain, files, nil
}

// callIndex is the transcripts holding each call, by callKey.
type callIndex map[string][]holder

// holder is one transcript holding a call.
type holder struct {
	file, session string
	named         []string // the other sessions its records name as the call's origin
	fork          bool
}

// add notes a record of call key in file; files are read one after another.
func (index callIndex) add(key, file string, line *transcript.ClaudeRecord) {
	if index == nil {
		return
	}
	session := firstOf(line.SessionID)
	if stem := transcript.TranscriptStem(file); session == "" || session == stem {
		session = stem // no string of its own
	}
	holders := index[key]
	if n := len(holders); n == 0 || holders[n-1].file != file {
		holders = append(holders, holder{file: file, session: unique.Make(session).Value()})
		index[key] = holders
	}
	h := &holders[len(holders)-1]
	named := firstOf(forkedSession(line), line.NamedSession)
	if named != "" && named != session && !slices.Contains(h.named, named) {
		h.named = append(h.named, named)
	}
	h.fork = h.fork || truthy(line.ForkedFrom)
}

// read indexes the calls of a transcript the run does not replay.
func (index callIndex) read(file string) error {
	number := 0
	return eachLine(file, func(raw []byte) {
		number++
		line, _ := transcript.DecodeClaudeRecord(raw)
		if kind, _ := line.Kind(); kind != transcript.RoleAssistant {
			return
		}
		if message, usage, err := claudeMessage(&line); err == nil && usage != nil {
			index.add(callKey(&line, message, file, number), file, &line)
		}
	})
}

// owners names the owner of every call more than one transcript holds: the
// holder another copy names as its origin (session_id or forkedFrom), else the
// first holder not marked forkedFrom, in path order; "" when every holder is a
// marked fork copy and the origin lies outside the scan. Asked once every
// transcript is indexed, so attribution never depends on scan order; a
// session_id mismatch alone marks no copy.
func (index callIndex) owners() map[string]string {
	owners := map[string]string{}
	for key, holders := range index {
		if len(holders) < 2 {
			continue
		}
		var named []string
		for _, h := range holders {
			named = append(named, h.named...)
		}
		slices.SortFunc(holders, func(left, right holder) int { return strings.Compare(left.file, right.file) })
		owner := ""
		for _, h := range holders {
			if h.fork {
				continue
			}
			if slices.Contains(named, h.session) {
				owner = h.file
				break
			}
			if owner == "" {
				owner = h.file
			}
		}
		owners[key] = owner
	}
	return owners
}

// collectRuns reads every transcript in the window once, replays the session
// selected, then folds sub-folder chats onto their shortest enclosing project.
// Which copy of a call is billed is known only once every transcript is read,
// and dollars add up in file order, so each one's replay events (a small part
// of its bytes, never its text) wait for the last read and are let go as they
// are replayed.
func (a *auditor) collectRuns() error {
	domain, files, err := a.ownership()
	if err != nil {
		return err
	}
	a.scan.roots = domain
	if a.ledgerDir != "" {
		// a listing that fails is measureLedgers' to report; the facts are then read when it asks
		ids, _, _ := costledger.SessionIDs(a.ledgerDir)
		for _, id := range ids {
			a.ledgered[id] = true
		}
	}
	index := callIndex{}
	session := a.opts.session
	skipped := 0
	var unreadable, fileErrors []string
	collected := make([]*collected, len(files))
	for i, file := range files {
		if session != "" && !strings.HasPrefix(transcript.TranscriptSession(file), session) {
			skipped++
			if err := index.read(file); err != nil {
				a.scan.readErrors = append(a.scan.readErrors, file+": "+describe(err))
			}
			continue
		}
		a.scan.files++
		// an unreadable transcript is named twice: its calls were not indexed, nor replayed
		indexErrors := a.scan.readErrors
		a.scan.readErrors = nil
		collected[i], err = a.collect(file, index)
		fileErrors = append(fileErrors, a.scan.readErrors...)
		a.scan.readErrors = indexErrors
		if err != nil {
			failed := file + ": " + describe(err)
			a.scan.readErrors = append(a.scan.readErrors, failed)
			fileErrors = append(fileErrors, failed)
			unreadable = append(unreadable, failed)
		}
	}
	a.scan.readErrors = append(a.scan.readErrors, fileErrors...)
	a.owners, index = index.owners(), nil
	for i, file := range files {
		if collected[i] == nil {
			continue
		}
		if r := a.replay(file, collected[i]); r != nil {
			a.runs = append(a.runs, r)
		}
		collected[i] = nil
	}
	// --session: the selector a sub-agent-orchestrated run HAS. A chat title exists only on a
	// main chat, so --family alone cannot select a family whose work an agent orchestrated.
	if session != "" {
		if len(a.runs) == 0 && len(a.scan.copiesOnly) == 0 {
			if a.scan.files != 0 {
				suffix := ""
				if len(unreadable) != 0 {
					suffix = "; unreadable: " + strings.Join(unreadable, "; ")
				}
				return failure("--session %s matched %d transcripts in this window but read no call from them%s",
					session, a.scan.files, suffix)
			}
			return usageError("--session %s matched none of the %d transcripts in this window; pass a session-id "+
				"prefix as it appears in the transcript path", session, len(files))
		}
		if len(a.runs) == 0 {
			var sids []string
			seen := map[string]bool{}
			for _, item := range a.scan.copiesOnly {
				if !seen[item.sid] {
					seen[item.sid] = true
					sids = append(sids, item.sid)
				}
			}
			a.scan.notes = append(a.scan.notes, "--session "+session+
				": matched only transcripts holding copied calls (billed to their origin): "+strings.Join(sids, ", "))
		} else {
			a.scan.notes = append(a.scan.notes, "--session "+session+": "+num(float64(skipped))+
				" transcripts outside that session not replayed; ownership read "+num(float64(len(files)))+" transcripts")
		}
	}
	// fold sub-folder chats onto the shortest enclosing project root (never onto a bare home dir)
	var projects []string
	seen := map[string]bool{}
	for _, r := range a.runs {
		if !seen[r.project] {
			seen[r.project] = true
			if r.project != "" && !isHome(r.project) {
				projects = append(projects, r.project)
			}
		}
	}
	sort.SliceStable(
		projects,
		func(left, right int) bool { return utf16Len(projects[left]) < utf16Len(projects[right]) },
	)
	for _, r := range a.runs {
		for _, root := range projects {
			if r.project == root || strings.HasPrefix(r.project, root+"/") {
				r.project = root
				break
			}
		}
	}
	return nil
}
