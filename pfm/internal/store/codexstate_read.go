package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// codexStateReads keeps each state store's threads as this process last read
// them. One scan asks for them up to three times (the index, the live-process
// resolver, the pane reconcile), and a long-lived process asks on every scan.
var codexStateReads sync.Map // file path -> codexStateRead

type codexStateRead struct {
	stamp   string
	threads []CodexThread
}

// cachedCodexState returns file's threads, read again only once the store has
// changed (sqlitedb.ChangeStamp); a store with no stamp is read every time. The
// stamp is taken before the read, so a commit racing it costs the next caller a
// read, never a miss. The threads are shared: never written.
func cachedCodexState(ctx context.Context, database *Store, file string) ([]CodexThread, error) {
	stamp := sqlitedb.ChangeStamp(file)
	if held, found := codexStateReads.Load(file); found && stamp != "" {
		if read, ok := held.(codexStateRead); ok && read.stamp == stamp {
			return read.threads, nil
		}
	}
	threads, saved := database.savedCodexState(ctx, file, stamp)
	var err error
	if !saved {
		if threads, err = readCodexState(ctx, file); err == nil {
			database.saveCodexState(ctx, file, stamp, threads)
		}
	}
	if err == nil && stamp != "" {
		codexStateReads.Store(file, codexStateRead{stamp: stamp, threads: threads})
	}
	return threads, err
}

// readCodexState reads one state store, read-only while Codex writes it.
func readCodexState(ctx context.Context, file string) (threads []CodexThread, returnErr error) {
	db, err := sqlitedb.OpenReadOnly(file, 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("open Codex state store %q: %w", file, err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close Codex state store %q: %w", file, err))
		}
	}()

	columns, err := codexStateColumns(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("read Codex state schema %q: %w", file, err)
	}
	for _, required := range []string{"id", "cwd", "created_at", "thread_source"} {
		if _, found := columns[required]; !found {
			return nil, fmt.Errorf(
				"state store for Codex %q has no threads.%s column",
				file,
				required,
			)
		}
	}

	query := "SELECT id, COALESCE(cwd, ''), COALESCE(created_at, 0), " +
		codexStateColumn(columns, "source", "''") + ", " +
		codexStateColumn(columns, "thread_source", "''") + ", " +
		codexStateColumn(columns, "archived", "0") + ", " +
		codexStateColumn(columns, "rollout_path", "''") + ", " +
		codexStateColumn(columns, "name", "''") + ", " +
		codexStateColumn(columns, "title", "''") + ", " +
		codexStateColumn(columns, "first_user_message", "''") + ", " +
		codexStateColumn(columns, "preview", "''") + ", " +
		codexStateColumn(columns, "updated_at", "0") + ", " +
		codexStateColumn(columns, "recency_at", "0") + ", " +
		codexStateColumn(columns, "tokens_used", "0") +
		" FROM threads ORDER BY id"
	read := obs.SQL(ctx, engine.MustLookup(engine.Codex).LongName, query)
	rows, err := db.QueryContext(ctx, query)
	read.End(-1, err)
	if err != nil {
		return nil, fmt.Errorf("query Codex state store %q: %w", file, err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close Codex state rows %q: %w", file, err))
		}
	}()

	threads = make([]CodexThread, 0)
	// One row Codex wrote in a shape pfm cannot read costs that row, never
	// the generation: the count and the first cause are named once.
	unreadable := 0
	var firstUnreadable error
	defer func() {
		if unreadable > 0 {
			obs.Logger(ctx).Warn("store.codex_rows.skipped",
				"path", file, "count", unreadable, obs.FieldErr, firstUnreadable.Error())
		}
	}()
	for rows.Next() {
		var thread CodexThread
		var threadSource, title, firstUserMessage, preview string
		var archived, updatedAt, recencyAt, tokensUsed int64
		if err := rows.Scan(
			&thread.ID,
			&thread.CWD,
			&thread.CreatedAt,
			&thread.Source,
			&threadSource,
			&archived,
			&thread.RolloutPath,
			&thread.Name,
			&title,
			&firstUserMessage,
			&preview,
			&updatedAt,
			&recencyAt,
			&tokensUsed,
		); err != nil {
			if unreadable == 0 {
				firstUnreadable = err
			}
			unreadable++
			continue
		}
		if thread.ID == "" {
			continue
		}
		thread.UserThread = threadSource == "user"
		thread.Archived = archived != 0
		// Codex seeds title with the first prompt verbatim, so any difference
		// is the owner's own rename. An empty title is Codex's own blank, not
		// a name.
		thread.Renamed = title != "" && title != firstUserMessage
		thread.Title = strings.TrimSpace(title)
		thread.FirstPrompt = firstNonEmptyText(firstUserMessage, title, preview)
		thread.Prompted = thread.FirstPrompt != "" || tokensUsed > 0
		thread.ActivityAt = max(thread.CreatedAt, max(updatedAt, recencyAt))
		thread.StateFile = file
		threads = append(threads, thread)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate Codex state store %q: %w", file, err)
	}
	return threads, nil
}
