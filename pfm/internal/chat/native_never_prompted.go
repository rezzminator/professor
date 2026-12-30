package chat

// Whether a native chat has a conversation its engine can resume.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/seatrecipe"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// NeverPrompted reports whether the chat has no conversation its engine could
// resume: ClaudeNeverPrompted for Claude; for Codex no rollout of that id under
// any Codex home, the CODEX_HOME of the seat's recipe env among them; for
// OpenCode no session of that id in the OpenCode stores, one read at least; for
// omp no session file of that id, which omp writes at its first answer.
// Every unknown answers false, so the chat resumes as recorded.
func NeverPrompted(
	ctx context.Context,
	runtime config.Runtime,
	engine pfmengine.ID,
	session string,
	env []string,
	stderr io.Writer,
) bool {
	if session == "" {
		return false
	}
	switch engine {
	case pfmengine.Codex:
		homes := seatrecipe.CodexSeatHomes(runtime, env)
		if len(homes) == 0 {
			return false
		}
		path, err := transcript.FindCodexHistory(ctx, homes, session)
		if err != nil {
			fmt.Fprintf(stderr, "pfm chat open: chat %s: look for its rollout: %v; resuming it\n", session, err)
		}
		return err == nil && path == ""
	case pfmengine.OMP:
		homes := seatrecipe.OMPSeatHomes(runtime, env)
		if len(homes) == 0 {
			return false
		}
		path, err := transcript.FindOMPSession(homes, session)
		if err != nil {
			fmt.Fprintf(stderr, "pfm chat open: chat %s: look for its omp session: %v; resuming it\n", session, err)
		}
		return err == nil && path == ""
	case pfmengine.OpenCode:
		read := false
		for _, root := range runtime.Paths.Roots[pfmengine.OpenCode] {
			_, err := index.ReadOpenCodeSessionRows(ctx, root, session)
			if errors.Is(err, index.ErrNoOpenCodeSession) {
				read = true
				continue
			}
			if err != nil { // a store that cannot be read proves nothing, an absent one holds nothing to resume
				if !errors.Is(err, index.ErrNoOpenCodeStore) {
					fmt.Fprintf(
						stderr, "pfm chat open: chat %s: read OpenCode sessions: %v; resuming it\n", session, err,
					)
					return false
				}
				continue
			}
			return false
		}
		return read // no store read at all proves nothing
	}
	return ClaudeNeverPrompted(ctx, runtime, engine, session, stderr)
}

// ClaudeNeverPrompted reports whether Claude chat session has no transcript: none
// indexed at an existing path, none named {session}.jsonl under any Claude
// root. Every unknown — no root configured, an index or a root that could not
// be read — answers false, so the chat resumes as recorded.
func ClaudeNeverPrompted(
	ctx context.Context,
	runtime config.Runtime,
	engine pfmengine.ID,
	session string,
	stderr io.Writer,
) bool {
	// Every account keeps its transcripts under its own config dir, beside the machine's roots.
	roots := slices.Clone(runtime.Paths.Roots[pfmengine.Claude])
	for _, account := range runtime.Config.Accounts {
		root := filepath.Join(account.ConfigDir, "projects")
		if account.ConfigDir != "" && !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	if engine != pfmengine.Claude || session == "" || len(roots) == 0 {
		return false
	}
	transcripts, err := store.Open(store.WithWarningWriter(stderr))
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat open: chat %s: open transcript index: %v; resuming it\n", session, err)
		return false
	}
	record, indexed, err := transcripts.Transcript(ctx, session)
	if closeErr := transcripts.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat open: chat %s: read transcript index: %v; resuming it\n", session, err)
		return false
	}
	if indexed {
		if _, err := os.Stat(record.Path); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	found, errs := transcript.FindSessions(roots, session)
	if len(errs) > 0 {
		fmt.Fprintf(
			stderr, "pfm chat open: chat %s: look for its transcript: %v; resuming it\n",
			session, errors.Join(errs...),
		)
		return false
	}
	for _, path := range found {
		if filepath.Base(path) == session+".jsonl" {
			return false
		}
	}
	return true
}
