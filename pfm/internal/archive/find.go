package archive

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/codexmeta"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// findTranscript resolves a killed chat to the file that holds it. The store's
// engine is the hint, never the authority: a kill written before the lineage
// was indexed carries no engine at all.
//
// A non-nil error means the lookup could not run — a directory it needed to
// read or scan failed for a reason other than the ordinary "it isn't there" —
// and is distinct from an empty path, which means the lookup ran to
// completion and genuinely found nothing. With no engine named, an omp folder
// that could not be read is told only once no other engine holds the chat.
func (runner *Runner) findTranscript(chat KilledChat) (string, pfmengine.ID, error) {
	var ompErr error
	if chat.Engine == pfmengine.OMP || chat.Engine == "" {
		path, err := transcript.FindOMPSession(runner.paths.Roots[pfmengine.OMP], chat.ID)
		if err != nil {
			ompErr = fmt.Errorf("search for omp session %s: %w", chat.ID, err)
		}
		if path != "" || chat.Engine == pfmengine.OMP {
			return path, pfmengine.OMP, ompErr
		}
	}
	if chat.Engine != pfmengine.Codex {
		path, err := runner.findClaudeTranscript(chat.ID)
		if err != nil {
			return "", "", err
		}
		if path != "" {
			return path, pfmengine.Claude, nil
		}
	}
	path, err := runner.findCodexRollout(chat.ID)
	if err != nil {
		return "", "", err
	}
	if path != "" {
		return path, pfmengine.Codex, nil
	}
	if chat.Engine == pfmengine.Codex {
		path, err := runner.findClaudeTranscript(chat.ID)
		if err != nil {
			return "", "", err
		}
		if path != "" {
			return path, pfmengine.Claude, nil
		}
	}
	return "", "", ompErr
}

// findClaudeTranscript is the session transcript {id}.jsonl one project
// below a Claude root (transcript.FindSessions); "" when no root holds it. A
// place the search could not read is an error when nothing was found, so an
// unreadable root never reads as no transcript.
func (runner *Runner) findClaudeTranscript(id string) (string, error) {
	found, errs := transcript.FindSessions(runner.claudeRoots(), id)
	for _, path := range found {
		if filepath.Base(path) == id+".jsonl" {
			return path, nil
		}
	}
	if len(errs) != 0 {
		return "", fmt.Errorf("search for claude transcript %s: %w", id, errors.Join(errs...))
	}
	return "", nil
}

// findCodexRollout is the rollout under the first Codex root's sessions tree
// whose name carries id, plain or compressed, the plain twin winning
// (codexmeta.PreferPlain); "" when none does.
func (runner *Runner) findCodexRollout(id string) (string, error) {
	var found []string
	root := filepath.Join(firstEngineRoot(runner.paths.Roots[pfmengine.Codex]), "sessions")
	err := filepath.WalkDir(root, func(
		path string,
		entry fs.DirEntry,
		err error,
	) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if _, transcriptName := codexmeta.RolloutStem(entry.Name()); entry.IsDir() || !transcriptName ||
			!strings.Contains(entry.Name(), id) {
			return nil
		}
		found = append(found, path)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("scan %s for a codex rollout: %w", root, err)
	}
	if found = codexmeta.PreferPlain(found); len(found) != 0 {
		return found[0], nil
	}
	return "", nil
}

// claudeRoots is the runtime's Claude transcript roots.
func (runner *Runner) claudeRoots() []string {
	return append(
		[]string(nil),
		runner.paths.Roots[pfmengine.Claude]...,
	)
}
