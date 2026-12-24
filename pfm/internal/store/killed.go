package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

const (
	busyRetryDelay = 25 * time.Millisecond

	// effectiveKilled is a per-connection mirror of the shared store's killed
	// set, so the store health counts can express "killed" as a join. It is
	// refilled from the shared store on every read that consults it, which is
	// what lets a concurrent kill show up with no sync step in between.
	effectiveKilled = "temp.effective_killed"

	effectiveKilledDDL = `
CREATE TABLE IF NOT EXISTS ` + effectiveKilled + `(
  uuid TEXT PRIMARY KEY,
  killed_at INTEGER NOT NULL
)`
)

// Kill records a permanent kill or a /clear prompt-baseline kill in the shared
// store. A persistent SQLITE_BUSY is retried, reported, and returned so a
// caller never reports an unrecorded decision as durable.
func (s *Store) Kill(ctx context.Context, killed Killed) error {
	if killed.BaselinePrompts != nil {
		baseline := *killed.BaselinePrompts
		return s.killedWrite(ctx, "kill", killed.ID, func() error {
			return s.state.KillUntilPrompt(ctx, killed.ID, killed.KilledAt, baseline)
		})
	}
	return s.killedWrite(ctx, "kill", killed.ID, func() error {
		return s.state.Kill(ctx, killed.ID, killed.KilledAt)
	})
}

// KillWithRevision records a permanent kill; only an inserted row gets a rollback identity.
func (s *Store) KillWithRevision(ctx context.Context, killed Killed) (string, error) {
	var revision string
	err := s.killedWrite(ctx, "kill", killed.ID, func() error {
		var writeErr error
		revision, writeErr = s.state.KillWithRevision(ctx, killed.ID, killed.KilledAt)
		return writeErr
	})
	return revision, err
}

// UnkillIfRevision never removes a concurrent kill or post-exit reassertion.
func (s *Store) UnkillIfRevision(ctx context.Context, id, revision string) (bool, error) {
	var removed bool
	err := s.killedWrite(ctx, "rollback", id, func() error {
		var writeErr error
		removed, writeErr = s.state.UnkillIfRevision(ctx, id, revision)
		return writeErr
	})
	return removed, err
}

// Unkill removes a kill from the shared store under the same busy policy.
func (s *Store) Unkill(ctx context.Context, id string) (bool, error) {
	var removed bool
	err := s.killedWrite(ctx, "unkill", id, func() error {
		var writeErr error
		removed, writeErr = s.state.Unkill(ctx, id)
		return writeErr
	})
	return removed, err
}

// ReassertKill makes a standing kill permanent without recreating a removed row.
func (s *Store) ReassertKill(ctx context.Context, id string) (bool, error) {
	var reasserted bool
	err := s.killedWrite(ctx, "reassert", id, func() error {
		var writeErr error
		reasserted, writeErr = s.state.ReassertKill(ctx, id)
		return writeErr
	})
	return reasserted, err
}

func (s *Store) killedWrite(
	ctx context.Context,
	action string,
	id string,
	write func() error,
) error {
	// The ONLY busy-retry loop in the package, so Retries lives here: the
	// fleetdb statement underneath write() already records its own verb and
	// table, and this record adds the retry count around the whole attempt.
	op := obs.SQL(ctx, storeKind, "UPDATE hidden")
	err := write()
	if !sqlitedb.Busy(err) {
		op.End(1, err)
		return err
	}

	timer := s.clockTimer(busyRetryDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		op.End(1, ctx.Err())
		return ctx.Err()
	case <-timer.C():
	}

	op.Retries++
	err = write()
	if !sqlitedb.Busy(err) {
		op.End(1, err)
		return err
	}

	op.End(1, err)
	s.warningf(
		"WARNING: pfm could not %s %q in %s: SQLite remained busy after "+
			"retry; the change was NOT written\n",
		action,
		id,
		s.state.Path(),
	)
	counterCtx, cancel := context.WithTimeout(context.Background(), clock.Bound(100*time.Millisecond))
	defer cancel()
	if counterErr := s.IncrementMeta(counterCtx, "busy_"+action+"_warnings"); counterErr != nil {
		s.warningf(
			"WARNING: pfm could not record the busy-warning counter for %s %q in %s: %v\n",
			action,
			id,
			s.state.Path(),
			counterErr,
		)
	}
	return err
}

// UpsertKilled inserts or replaces a row in the RETIRED local killed table.
// Only the v1→v2 Codex lineage migration calls it, and only to tidy rows that
// the shared store adopts during migration; no live kill reaches this table.
func (tx *ImmediateTx) UpsertKilled(ctx context.Context, killed Killed) error {
	return upsertKilled(ctx, tx, killed)
}

func upsertKilled(ctx context.Context, db queryExecer, killed Killed) error {
	_, err := execWrite(ctx, db, `
INSERT INTO hidden (id, engine, hidden_at, baseline_prompts)
VALUES (?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  engine=excluded.engine,
  hidden_at=excluded.hidden_at,
  baseline_prompts=excluded.baseline_prompts`,
		killed.ID,
		string(killed.Engine),
		killed.KilledAt,
		killed.BaselinePrompts,
	)
	if err != nil {
		return fmt.Errorf("upsert killed chat %q: %w", killed.ID, err)
	}
	return nil
}

// Killed reports whether one chat is killed, by exact chat ID.
func (s *Store) Killed(ctx context.Context, id string) (Killed, bool, error) {
	records, err := s.activeKilledRecords(ctx)
	if err != nil {
		return Killed{}, false, err
	}
	record, found := records[id]
	if !found {
		return Killed{}, false, nil
	}
	engines, err := s.deriveEngines(ctx, []string{id})
	if err != nil {
		return Killed{}, false, err
	}
	return Killed{
		ID: id, Engine: engines[id], KilledAt: record.KilledAt,
		BaselinePrompts: record.AtPayload,
	}, true, nil
}

// KilledChats returns the shared database's killed rows ordered by chat ID.
func (s *Store) KilledChats(ctx context.Context) ([]Killed, error) {
	records, err := s.activeKilledRecords(ctx)
	if err != nil {
		return nil, err
	}
	killedAt := make(map[string]int64, len(records))
	for id, record := range records {
		killedAt[id] = record.KilledAt
	}
	ids := fleetdb.SortedIDs(killedAt)
	derive := s.deriveEngines
	if !s.readOnly && s.transcripts != nil {
		derive = s.cachedEngines
	}
	engines, err := derive(ctx, ids)
	if err != nil {
		return nil, err
	}
	killedChats := make([]Killed, 0, len(ids))
	for _, id := range ids {
		record := records[id]
		killedChats = append(killedChats, Killed{
			ID:              id,
			Engine:          engines[id],
			KilledAt:        record.KilledAt,
			BaselinePrompts: record.AtPayload,
		})
	}
	if len(killedChats) == 0 {
		return nil, nil
	}
	return killedChats, nil
}

// activeKilledRecords expires prompt-baseline kills whose indexed transcript
// has grown. The conditional shared-store delete protects a concurrent newer
// /clear or explicit permanent kill from the stale read/delete race. A kill it
// cannot expire stays killed, warned, and is tried again on the next read.
func (s *Store) activeKilledRecords(
	ctx context.Context,
) (map[string]fleetdb.KilledRecord, error) {
	for attempt := 1; ; attempt++ {
		records, err := s.state.KilledRecords(ctx)
		if err != nil {
			return nil, err
		}
		ids := make([]string, 0, len(records))
		for id, record := range records {
			if record.AtPayload != nil {
				ids = append(ids, id)
			}
		}
		counts, err := s.transcriptPromptCounts(ctx, ids)
		if err != nil {
			return nil, err
		}
		raced := false
		for id, record := range records {
			if record.AtPayload == nil || counts[id] <= *record.AtPayload {
				continue
			}
			removed := false
			err := s.killedWrite(ctx, "auto-unkill", id, func() error {
				var deleteErr error
				removed, deleteErr = s.state.UnkillIfPayload(ctx, id, *record.AtPayload)
				return deleteErr
			})
			if err != nil {
				if !sqlitedb.Busy(err) { // killedWrite already warned a busy store
					s.warningf("WARNING: pfm could not lift the expired clear-kill of %q in %s; it stays killed: %v\n",
						id, s.state.Path(), err)
				}
				continue
			}
			if removed {
				delete(records, id)
			} else {
				raced = true
			}
		}
		if !raced {
			return records, nil
		}
		if attempt == 3 {
			s.warningf("WARNING: pfm's clear-kill state in %s changed during each of %d auto-unkill passes; "+
				"the chats whose kill changed stay killed until the next read\n", s.state.Path(), attempt)
			return records, nil
		}
	}
}

func (s *Store) transcriptPromptCounts(
	ctx context.Context,
	ids []string,
) (map[string]int64, error) {
	counts := make(map[string]int64, len(ids))
	for start := 0; start < len(ids); start += BatchSize {
		end := min(start+BatchSize, len(ids))
		chunk := ids[start:end]
		arguments := make([]any, len(chunk))
		for index, id := range chunk {
			arguments[index] = id
		}
		rows, err := s.logged().QueryContext(
			ctx,
			"SELECT uuid,prompt_count FROM transcripts WHERE uuid IN ("+placeholders(len(chunk))+")",
			arguments...,
		)
		if err != nil {
			return nil, fmt.Errorf("query clear-kill prompt counts: %w", err)
		}
		for rows.Next() {
			var id string
			var count int64
			if err := rows.Scan(&id, &count); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("scan clear-kill prompt count: %w", err)
			}
			counts[id] = count
		}
		if err := rows.Close(); err != nil {
			return nil, fmt.Errorf("close clear-kill prompt counts: %w", err)
		}
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("iterate clear-kill prompt counts: %w", err)
		}
	}
	unresolved := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if _, found := counts[id]; !found {
			unresolved[id] = struct{}{}
		}
	}
	if len(unresolved) == 0 {
		return counts, nil
	}
	lineages, _, err := s.codexLineages(ctx)
	if err != nil {
		return nil, fmt.Errorf("query clear-kill Codex prompt counts: %w", err)
	}
	for index := range lineages {
		lineage := &lineages[index]
		if _, found := unresolved[lineage.RootID]; found {
			counts[lineage.RootID] = lineage.PromptCount
		}
		for _, member := range lineage.MemberIDs {
			if _, found := unresolved[member]; found {
				counts[member] = lineage.PromptCount
			}
		}
	}
	return counts, nil
}

// scanKilled reads a row of the RETIRED local killed table, which still has the
// engine and baseline_prompts columns. The v1→v2 Codex lineage migration and
// the orphan report are its only readers.
func scanKilled(row rowScanner) (Killed, error) {
	var killed Killed
	var engine string
	var baseline sql.NullInt64
	err := row.Scan(
		&killed.ID,
		&engine,
		&killed.KilledAt,
		&baseline,
	)
	if baseline.Valid {
		killed.BaselinePrompts = &baseline.Int64
	}
	if err != nil {
		return killed, err
	}
	id, err := pfmengine.Parse(engine)
	if err != nil {
		return Killed{}, fmt.Errorf("pfm.db row %s: %w", killed.ID, err)
	}
	killed.Engine = id
	return killed, nil
}

func placeholders(count int) string {
	if count <= 0 {
		return "NULL"
	}
	marks := make([]byte, 0, count*2-1)
	for index := 0; index < count; index++ {
		if index > 0 {
			marks = append(marks, ',')
		}
		marks = append(marks, '?')
	}
	return string(marks)
}

// syncEffectiveKilled refills the per-connection mirror of the shared killed
// set. Every query that joins against effectiveKilled calls this first: the
// mirror is a query convenience, never a second copy of the truth.
func (s *Store) syncEffectiveKilled(ctx context.Context) error {
	records, err := s.activeKilledRecords(ctx)
	if err != nil {
		return err
	}
	if _, err := s.logged().ExecContext(ctx, effectiveKilledDDL); err != nil {
		return fmt.Errorf("create effective killed mirror: %w", err)
	}
	if _, err := s.logged().ExecContext(
		ctx,
		"DELETE FROM "+effectiveKilled,
	); err != nil {
		return fmt.Errorf("clear effective killed mirror: %w", err)
	}
	ids := make([]string, 0, len(records))
	for id := range records {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for start := 0; start < len(ids); start += BatchSize {
		end := min(start+BatchSize, len(ids))
		arguments := make([]any, 0, (end-start)*2)
		values := make([]byte, 0, (end-start)*8)
		for index := start; index < end; index++ {
			if index > start {
				values = append(values, ',')
			}
			values = append(values, "(?,?)"...)
			arguments = append(arguments, ids[index], records[ids[index]].KilledAt)
		}
		if _, err := s.logged().ExecContext(
			ctx,
			"INSERT INTO "+effectiveKilled+"(uuid,killed_at) VALUES "+string(values),
			arguments...,
		); err != nil {
			return fmt.Errorf("fill effective killed mirror: %w", err)
		}
	}
	return nil
}
