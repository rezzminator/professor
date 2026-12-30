package digest

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/codexmeta"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
	"github.com/rezzminator/professor/pfm/internal/pyvalue"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// nameTail is how much of a session transcript's end the name lookup reads.
const nameTail = 256 * 1024

var (
	agentPathTarget = lazyregexp.MustCompile(`^/root(?:/[0-9A-Za-z_-]+)+$`)
	idTarget        = lazyregexp.MustCompile(`^[0-9A-Za-z_-]{6,}$`)
	tailStamp       = lazyregexp.MustCompile(`"timestamp"[ \t\n\r\f\v]*:[ \t\n\r\f\v]*"([^"]+)"`)
	statTarget      = os.Stat // a test swaps it to watch the file lookup
)

// resolver turns a target into one transcript path over pfm's roots and the
// run's extra --root directories; out collects its warnings.
type resolver struct {
	ctx      context.Context
	env      Env
	extra    []string
	out      *Output
	openCode struct {
		read   bool
		stores int
		hits   []openCodeHit
		failed []error
	}
}

// resolve is the transcript a target names: a Codex agent path by its rollout's session_meta (never as a file:
// it names none, and /root may be closed to the caller), a file or OpenCode locator as given, an id or prefix
// by file name or OpenCode session id, else a Claude chat name or an OpenCode or omp session by its title.
func (finder *resolver) resolve(target string) (string, error) {
	if agentPathTarget.MatchString(target) {
		hits, unreadable, errs := codexmeta.AgentPathRollouts(finder.ctx, finder.env.CodexHomes, finder.extra, target)
		listed := make([]string, 0, len(unreadable)+len(errs))
		for _, entry := range unreadable {
			listed = append(listed, fmt.Sprintf("%s (%v)", entry.Path, entry.Err))
		}
		for _, err := range errs {
			listed = append(listed, err.Error())
		}
		return finder.pick(target, hits, listed)
	}
	if info, err := statTarget(target); err == nil && info.Mode().IsRegular() {
		return target, nil
	}
	if _, _, ok := splitOpenCodeLocator(target); ok {
		return target, nil
	}
	if _, transcriptName := codexmeta.RolloutStem(target); filepath.IsAbs(target) ||
		strings.HasPrefix(target, "~") || strings.HasPrefix(target, ".") || transcriptName {
		return "", runtimeFailure("no such transcript file: %s", target)
	}
	id := strings.TrimPrefix(target, "agent-")
	var hits []string
	var failed []error
	if idTarget.MatchString(id) {
		hits, failed = finder.idHits(id)
	}
	if len(hits) != 0 {
		finder.warnUnreadable(target, failed)
		return finder.pick(target, hits, nil)
	}
	return finder.byName(target, failed)
}

// warnUnreadable warns of the places the id search could not read, beside
// the transcript it resolved.
func (finder *resolver) warnUnreadable(target string, failed []error) {
	if len(failed) != 0 {
		finder.out.Warnings = append(finder.out.Warnings, fmt.Sprintf("%s%d places unreadable while resolving %s: %s",
			warningPrefix, len(failed), target, joinErrors(failed)))
	}
}

// idHits lists every transcript whose file name carries id: a Claude session
// or sub-agent, a Codex rollout, an omp chat, any of them below an extra root, and every
// OpenCode session whose id starts with id (read only for an id shaped like
// one, so a Claude or Codex id never waits on or warns of the store).
func (finder *resolver) idHits(id string) (hits []string, failed []error) {
	if strings.HasPrefix(id, openCodeSessionPrefix) {
		sessions, errs := finder.openCodeSessions()
		failed = append(failed, errs...)
		for at := range sessions {
			if strings.HasPrefix(sessions[at].session.ID, id) {
				hits = append(hits, sessions[at].locator())
			}
		}
	}
	claude, errs := transcript.FindSessions(finder.env.ClaudeRoots, id)
	hits, failed = append(hits, claude...), append(failed, errs...)
	agents, errs := transcript.FindSubagents(finder.env.ClaudeRoots, id)
	hits, failed = append(hits, agents...), append(failed, errs...)
	for _, home := range finder.env.CodexHomes {
		rollouts, errs := codexmeta.WalkRollouts(finder.ctx, home, codexmeta.SessionsDir, codexmeta.ArchivedSessionsDir)
		failed = append(failed, errs...)
		for _, rollout := range rollouts {
			if strings.Contains(strings.TrimPrefix(filepath.Base(rollout.Path), rolloutPrefix), id) {
				hits = append(hits, rollout.Path)
			}
		}
	}
	chats, errs := finder.ompIDHits(id)
	hits, failed = append(hits, chats...), append(failed, errs...)
	for _, root := range finder.extra {
		found, err := extraRootHits(root, id)
		hits = append(hits, found...)
		if err != nil {
			failed = append(failed, err)
		}
	}
	return hits, failed
}

const rolloutPrefix = "rollout-"

// extraRootHits walks root for {id}*.jsonl, agent-{id}*.jsonl, an omp session's
// {timestamp}_{id}*.jsonl and rollout-*{id}*.jsonl, plain or compressed, a compressed rollout dropped
// beside its plain twin (codexmeta.PreferPlain), a dot-named entry skipped; a
// missing root holds nothing.
func extraRootHits(root, id string) ([]string, error) {
	var hits []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == root && errors.Is(walkErr, fs.ErrNotExist) {
				return filepath.SkipAll
			}
			return walkErr
		}
		name := entry.Name()
		if path != root && strings.HasPrefix(name, ".") {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		ompID, _ := pfmengine.OMPFileID(name)
		if strings.HasSuffix(name, ".jsonl") && (strings.HasPrefix(name, id) || strings.HasPrefix(name, "agent-"+id) ||
			strings.HasPrefix(ompID, id)) ||
			codexmeta.IsRolloutName(name) && strings.Contains(name[len(rolloutPrefix):], id) {
			hits = append(hits, path)
		}
		return nil
	})
	hits = codexmeta.PreferPlain(hits)
	if err != nil {
		return hits, fmt.Errorf("search %s: %w", root, err)
	}
	return hits, nil
}

// pick is the one transcript hits name: none is NOT FOUND, several are
// AMBIGUOUS; unreadable lists the candidates that could not be read, a
// warning beside a hit.
func (finder *resolver) pick(target string, hits, unreadable []string) (string, error) {
	hits = uniqueResolved(hits)
	if len(hits) == 0 {
		tail := ""
		if len(unreadable) != 0 {
			tail = fmt.Sprintf("; %d rollouts unreadable: %s", len(unreadable), strings.Join(unreadable, " "))
		}
		return "", runtimeFailure("NOT FOUND %s — searched %s%s", target, finder.searched(), tail)
	}
	if len(hits) > 1 {
		sort.Strings(hits)
		return "", runtimeFailure("AMBIGUOUS %s — %d transcripts: %s", target, len(hits), strings.Join(hits, " "))
	}
	if len(unreadable) != 0 {
		finder.out.Warnings = append(finder.out.Warnings, fmt.Sprintf("%s%d rollouts unreadable while resolving %s: %s",
			warningPrefix, len(unreadable), target, strings.Join(unreadable, " ")))
	}
	return hits[0], nil
}

// searched names every root that exists, Claude roots first, an OpenCode
// root by its store.
func (finder *resolver) searched() string {
	var roots []string
	for _, group := range [][]string{finder.env.ClaudeRoots, finder.env.CodexHomes} {
		for _, root := range group {
			if info, err := os.Stat(root); err == nil && info.IsDir() {
				roots = append(roots, root)
			}
		}
	}
	for _, root := range finder.env.OpenCodeRoots {
		if _, err := os.Stat(index.OpenCodeStorePath(root)); err == nil {
			roots = append(roots, index.OpenCodeStorePath(root))
		}
	}
	for _, root := range finder.env.OMPRoots {
		if info, err := os.Stat(pfmengine.OMPSessionsRoot(root)); err == nil && info.IsDir() {
			roots = append(roots, pfmengine.OMPSessionsRoot(root))
		}
	}
	for _, root := range finder.extra {
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			roots = append(roots, root)
		}
	}
	if len(roots) == 0 {
		return "no root exists"
	}
	return strings.Join(roots, ", ")
}

// byName is the Claude session transcript whose last title is target, over
// every directory below the Claude roots and the extra roots, or the OpenCode
// or omp session titled target. A place that
// could not be read makes the lookup INCOMPLETE, never NOT FOUND, unless one
// chat answered anyway, which then comes with a warning naming the places; a
// place that vanished since it was listed is nothing to read. idFailed,
// the places the id search before it could not read (a Codex home among
// them), is a warning beside a found chat and named in a NOT FOUND. A done
// context stops the walk between directories and files and is returned as it
// is.
func (finder *resolver) byName(target string, idFailed []error) (string, error) {
	var files, unreadable []string
	var pending []string
	for _, root := range finder.env.ClaudeRoots {
		info, err := os.Stat(root)
		switch {
		case err == nil && info.IsDir():
			pending = append(pending, root)
		case err == nil:
			unreadable = append(unreadable, root+" (not a directory)")
		case errors.Is(err, fs.ErrNotExist):
			if _, linkErr := os.Lstat(root); linkErr == nil {
				unreadable = append(unreadable, fmt.Sprintf("%s (%v)", root, err))
			}
		default:
			unreadable = append(unreadable, fmt.Sprintf("%s (%v)", root, err))
		}
	}
	pending = append(pending, finder.extra...)
	visited := map[string]bool{}
	for len(pending) != 0 {
		if err := finder.ctx.Err(); err != nil {
			return "", err
		}
		folder := resolvedPath(pending[len(pending)-1])
		pending = pending[:len(pending)-1]
		if visited[folder] {
			continue
		}
		visited[folder] = true
		entries, err := os.ReadDir(folder)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			unreadable = append(unreadable, fmt.Sprintf("%s (%v)", folder, err))
			continue
		}
		for _, entry := range entries {
			path := filepath.Join(folder, entry.Name())
			info, err := os.Stat(path)
			switch {
			case errors.Is(err, fs.ErrNotExist) && !isLink(path):
				// Deleted since the listing: there is nothing to read there.
			case err != nil:
				unreadable = append(unreadable, fmt.Sprintf("%s (%v)", path, err))
			case info.IsDir():
				pending = append(pending, path)
			case strings.HasSuffix(entry.Name(), ".jsonl") && !strings.HasPrefix(entry.Name(), "agent-") &&
				!strings.HasPrefix(entry.Name(), rolloutPrefix):
				files = append(files, path)
			}
		}
	}
	files = uniqueResolved(files)
	type hit struct {
		path string
		tail []byte
	}
	var hits []hit
	for _, path := range files {
		if err := finder.ctx.Err(); err != nil {
			return "", err
		}
		tail, _, err := transcript.ReadTailLines(path, nameTail)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			unreadable = append(unreadable, fmt.Sprintf("%s (%v)", path, err))
			continue
		}
		name := transcript.TailTitle(tail)
		if name == "" {
			head, err := readOMPChat(path) // an extra root can hold omp sessions
			if err != nil {
				unreadable = append(unreadable, err.Error())
			}
			name = head.Title
		}
		if name != "" && strings.EqualFold(name, target) {
			hits = append(hits, hit{path: path, tail: tail})
		}
	}
	chats, errs := finder.ompChats()
	for _, err := range errs {
		unreadable = append(unreadable, err.Error())
	}
	for _, chat := range chats {
		if !strings.EqualFold(chat.head.Title, target) || // else one the extra roots already named
			slices.ContainsFunc(hits, func(known hit) bool { return known.path == resolvedPath(chat.path) }) {
			continue
		}
		tail, _, err := transcript.ReadTailLines(chat.path, nameTail)
		if err != nil {
			unreadable = append(unreadable, err.Error())
		}
		hits = append(hits, hit{path: chat.path, tail: tail})
	}
	sessions, errs := finder.openCodeSessions()
	for _, err := range errs {
		unreadable = append(unreadable, err.Error())
	}
	var named []openCodeHit
	for at := range sessions {
		if strings.EqualFold(sessions[at].session.Title, target) {
			named = append(named, sessions[at])
		}
	}
	found := len(hits) + len(named)
	if len(unreadable) != 0 && found != 1 {
		return "", runtimeFailure("INCOMPLETE name lookup for %s — %d discovery/read errors: %s",
			pyvalue.ReprString(target), len(unreadable), strings.Join(unreadable, " "))
	}
	switch found {
	case 1:
		finder.warnUnreadable(target, idFailed)
		if len(unreadable) != 0 {
			finder.out.Warnings = append(finder.out.Warnings, fmt.Sprintf(
				"%s%d places unreadable while resolving %s, which names one chat: %s",
				warningPrefix, len(unreadable), target, strings.Join(unreadable, " ")))
		}
		if len(named) == 1 {
			return named[0].locator(), nil
		}
		return hits[0].path, nil
	case 0:
		missed := ""
		if len(idFailed) != 0 {
			missed = fmt.Sprintf("; %d places unreadable while resolving: %s", len(idFailed), joinErrors(idFailed))
		}
		titles := ""
		if finder.openCode.stores != 0 {
			titles = fmt.Sprintf(" and %d OpenCode session titles", len(sessions))
		}
		if len(chats) != 0 {
			titles += fmt.Sprintf(" and %d omp session titles", len(chats))
		}
		return "", runtimeFailure("NOT FOUND %s — searched %s for an id or prefix; the name lookup over %d session "+
			"files (the last %d KB of each)%s found no chat whose last title is %s (a seat name resolves to its id "+
			"with `pfm chat resolve %s`, third column)%s", target, finder.searched(), len(files), nameTail/1024, titles,
			pyvalue.ReprString(target), target, missed)
	}
	sort.Slice(hits, func(left, right int) bool { return hits[left].path < hits[right].path })
	rows := make([]string, len(hits))
	for row, found := range hits {
		last := "without a timestamp"
		if stamps := tailStamp.FindAllSubmatch(found.tail, -1); len(stamps) != 0 {
			last = string(stamps[len(stamps)-1][1])
		}
		size := "size unreadable"
		if info, err := os.Stat(found.path); err != nil {
			size += ": " + err.Error()
		} else {
			size = strconv.FormatInt(info.Size(), 10) + " bytes"
		}
		rows[row] = found.path + " (" + size + ", last record " + last + ")"
	}
	if len(named) != 0 {
		rows = append(rows, openCodeNameRows(named)...)
		sort.Strings(rows)
	}
	return "", runtimeFailure("AMBIGUOUS %s — %d transcripts named %s: %s", target, len(rows),
		pyvalue.ReprString(target), strings.Join(rows, " "))
}
