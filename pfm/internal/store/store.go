// Package store owns the pfm SQLite schema and queries: the Store over this
// binary's cache (schema.sql, migration_v*.sql, migrated here) and the fleet's
// shared state (internal/fleetdb).
//
// candidates.go: DefaultCandidates, HiddenChats and LiveClaims, the default view's candidates and hidden totals.
// clearname.go: ReserveClearName and SeedClearTranscript, a /clear successor's name across both databases.
// codexstate.go: CodexThread, a conversation read from the Codex CLI's own SQLite state store.
// codexstate_read.go: one read of a state store, kept until the store changes.
// codexstate_saved.go: that read saved beside the cache, for the next process.
// continuation.go: CarryContinuedSchedules and ContinuationTail, schedules that follow a continued chat.
// ensured.go: ensureSchema, the additive columns and triggers an open ensures without a migration, once per cache.
// epic.go: EpicInjected and RecordEpicInjection, one epic injection per chat session.
// held.go: Held and NewHeld, one Store kept open across a long-lived reader's calls, reopened when a file is replaced or migrated.
// health.go: RowCounts, QuickCheck and the orphaned-kill sweep doctor reads.
// killed.go: Kill, Unkill and Killed, operator kills kept in the shared state.
// killed_engines.go: which engine owns each killed id.
// label.go: Label, the chat's pfm label by the one naming precedence.
// lineage.go: CodexLineage, one user-visible Codex conversation across its threads.
// lineage_cached.go: the indexed conversations, resolved once per write to the index.
// logged.go: the db door every cache statement is logged through.
// models.go: Transcript, Rollout, CxName, OpenCodeSession, OMPSession and Killed, the row types.
// ocsessions.go: the oc_sessions mirror of OpenCode's sessions.
// ompsessions.go: the omp_sessions index of omp's session files.
// open.go: Open, OpenContext and OpenMemory, the doors a Store is built through, and their options.
// queries.go: transcript, rollout, Codex-name and meta queries.
// readonly.go: OpenWithoutMigrating, both databases read-only for doctor; ChatCwds and ReadChatCwds, every indexed chat's working directory.
// rowcache.go: Transcripts and Rollouts, the index tables a Store rereads only where written since its last read.
// rowsnapshot.go: the index tables' rows saved beside the cache, where a new process's rowcache.go starts.
// space.go: ChatSpaces, each indexed chat's recorded space under every id its rows carry.
// summary.go: ChatSummary and PutChatSummary, the paid summary of a transcript frontier.
// tx.go: ImmediateTx, a BEGIN IMMEDIATE transaction.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

const (
	// SchemaVersion is the newest database schema understood by this binary.
	SchemaVersion = 10
)

//go:embed schema.sql
var schemaV1 string

//go:embed migration_v2.sql
var schemaV2 string

//go:embed migration_v3.sql
var schemaV3 string

//go:embed migration_v4.sql
var schemaV4 string

//go:embed migration_v5.sql
var schemaV5 string

//go:embed migration_v6.sql
var schemaV6 string

//go:embed migration_v7.sql
var schemaV7 string

//go:embed migration_v8.sql
var schemaV8 string

//go:embed migration_v9.sql
var schemaV9 string

//go:embed migration_v10.sql
var schemaV10 string

var migrations = [...]string{
	schemaV1,
	schemaV2,
	schemaV3,
	schemaV4,
	schemaV5,
	schemaV6,
	schemaV7,
	schemaV8,
	schemaV9,
	schemaV10,
}

// Store is a single-connection handle to the pfm SQLite database.
//
// It holds TWO databases, and the split is the whole point. `db` is this
// binary's private cache — transcripts, rollouts, Codex names — every row of it
// derived from files on disk and rebuildable by a rescan. `state` is the
// fleet's shared store at ~/.local/state/pfm/pfm.db. It holds
// operator decisions such as kills, teammates, and the primary account.
type Store struct {
	db       *sql.DB
	state    *fleetdb.Store
	path     string
	readOnly bool

	// The index tables as last read (rowcache.go), nil unless opened WithRowCache.
	transcripts *rowCache[Transcript]
	rollouts    *rowCache[Rollout]

	lineages lineageCache

	warnMu sync.Mutex
	warn   io.Writer
	clock  clock.Clock
}

func (s *Store) clockNow() time.Time {
	if s.clock == nil {
		return clock.Real.Now()
	}
	return s.clock.Now()
}

func (s *Store) clockTimer(duration time.Duration) clock.Timer {
	if s.clock == nil {
		return clock.Real.NewTimer(duration)
	}
	return s.clock.NewTimer(duration)
}

// SharedPath reports the shared state database this Store writes kills to.
func (s *Store) SharedPath() string { return s.state.Path() }

// SharedDegraded reports why the shared database half is unavailable, or nil.
func (s *Store) SharedDegraded() error { return s.state.Degraded() }

// Shared exposes the shared state store for the few callers that need it
// directly, including the teammate reaper.
func (s *Store) Shared() *fleetdb.Store { return s.state }

func (s *Store) migrate(ctx context.Context, existed bool) (returnErr error) {
	version, err := userVersion(ctx, s.logged())
	if err != nil {
		return err
	}
	if version < SchemaVersion {
		// Concurrent openers upgrade one at a time; the version read under
		// the lock is the one the steps below may trust.
		unlock, err := fleetdb.LockMigration(ctx, s.path)
		if err != nil {
			return err
		}
		defer func() { returnErr = errors.Join(returnErr, unlock()) }()
		if version, err = userVersion(ctx, s.logged()); err != nil {
			return err
		}
	}
	if version > SchemaVersion {
		// Migrations are ONE-WAY. A newer binary migrated this database;
		// every older binary on the machine is now locked out until it is
		// upgraded — there is no automatic downgrade, and hand-editing
		// user_version is only safe when the skipped migrations happen to
		// be purely additive, which nothing here guarantees. Say so where
		// the failure lands, with the recovery that always works.
		return fmt.Errorf(
			"database schema version %d is newer than supported version %d: "+
				"this pfm binary is OLDER than the one that migrated it — "+
				"upgrade every pfm on this machine, or restore a backup "+
				"(sqlite3 <db> \".backup <backup-before-upgrade>\") taken before the newer binary first ran; "+
				"migrations are one-way and no downgrade path exists",
			version,
			SchemaVersion,
		)
	}
	if version < SchemaVersion {
		if err := fleetdb.BackupBeforeMigration(ctx, s.db, s.path, version+1, existed); err != nil {
			return err
		}
	}

	if version == SchemaVersion {
		ensured, _, err := s.Meta(ctx, ensuredSchemaMeta)
		if err != nil {
			return err
		}
		if ensured == ensuredSchema {
			return nil // nothing to write: an open waits for no other writer
		}
	}

	if err := s.WithImmediateTx(ctx, func(tx *ImmediateTx) error {
		for next := version + 1; next <= 8; next++ {
			if _, err := tx.ExecContext(ctx, migrations[next-1]); err != nil {
				return fmt.Errorf("apply database migration %d: %w", next, err)
			}
			if _, err := tx.ExecContext(
				ctx,
				fmt.Sprintf("PRAGMA user_version=%d", next),
			); err != nil {
				return fmt.Errorf("set database schema version %d: %w", next, err)
			}
		}
		if version < 2 {
			if err := s.migrateCodexLineageKills(ctx, tx); err != nil {
				return fmt.Errorf("migrate Codex lineage kills: %w", err)
			}
		}
		return ensureSchema(ctx, tx)
	}); err != nil {
		return err
	}
	if version < 9 {
		if err := s.adoptLocalKills(ctx); err != nil {
			return fmt.Errorf("adopt cache kills before migration 9: %w", err)
		}
	}
	for next := max(version+1, 9); next <= SchemaVersion; next++ {
		if err := s.applyMigration(ctx, next); err != nil {
			return err
		}
	}
	return nil
}

// applyMigration runs migration next and stamps its version in one transaction.
func (s *Store) applyMigration(ctx context.Context, next int) error {
	return s.WithImmediateTx(ctx, func(tx *ImmediateTx) error {
		if _, err := tx.ExecContext(ctx, migrations[next-1]); err != nil {
			return fmt.Errorf("apply database migration %d: %w", next, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", next)); err != nil {
			return fmt.Errorf("set database schema version %d: %w", next, err)
		}
		return nil
	})
}

// adoptedKillsMeta marks the one-time move of kills out of this binary's
// private cache and into the fleet's shared store.
const adoptedKillsMeta = "shared_hidden_adopted"

// adoptLocalKills merges, once, the kills this binary used to keep to itself
// into the shared store, then stops consulting the local table for good.
//
// Local rows become shared rows before v9 drops the retired cache table.
func (s *Store) adoptLocalKills(ctx context.Context) error {
	done, found, err := s.Meta(ctx, adoptedKillsMeta)
	if err != nil {
		return err
	}
	if found && done == "1" {
		return nil
	}
	var hidden string
	err = s.logged().QueryRowContext(ctx,
		"SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'hidden'",
	).Scan(&hidden)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check kills awaiting adoption: %w", err)
	}

	rows, err := s.logged().QueryContext(ctx, "SELECT id, hidden_at FROM hidden")
	if err != nil {
		return fmt.Errorf("read kills awaiting adoption: %w", err)
	}
	adopted := make(map[string]int64)
	const read = "read kills awaiting adoption"
	if err := sqlitedb.Each(rows, read, read, func(rows *sql.Rows) error {
		var id string
		var killedAt int64
		if err := rows.Scan(&id, &killedAt); err != nil {
			// The kill is the operator's decision: a row whose id still reads is
			// adopted with its time unknown, so migration 9 never drops it unread.
			var at any
			if rows.Scan(&id, &at) != nil || id == "" {
				s.warningf("WARNING: pfm skipped a kill with no readable chat id in %s: %v\n", s.path, err)
				return nil
			}
			s.warningf("WARNING: pfm adopted the kill of %q from %s with its time unknown: %v\n", id, s.path, err)
			killedAt = 0
		}
		adopted[id] = killedAt
		return nil
	}); err != nil {
		return err
	}

	existing, err := s.state.KilledAt(ctx)
	if err != nil {
		return err
	}
	for _, id := range fleetdb.SortedIDs(adopted) {
		if _, alreadyShared := existing[id]; alreadyShared {
			continue
		}
		if err := s.state.Kill(ctx, id, adopted[id]); err != nil {
			return err
		}
	}
	return s.SetMeta(ctx, adoptedKillsMeta, "1")
}

func userVersion(ctx context.Context, query rowQueryer) (int, error) {
	var version int
	if err := query.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, fmt.Errorf("read database schema version: %w", err)
	}
	return version, nil
}

// UserVersion reports PRAGMA user_version.
func (s *Store) UserVersion(ctx context.Context) (int, error) {
	return userVersion(ctx, s.logged())
}

// Path reports the database pathname resolved when the Store was opened.
func (s *Store) Path() string {
	return s.path
}

// Stats reports database/sql pool statistics.
func (s *Store) Stats() sql.DBStats {
	return s.db.Stats()
}

// Close closes both SQLite handles.
func (s *Store) Close() error {
	return errors.Join(s.db.Close(), s.state.Close())
}

func (s *Store) warningf(format string, args ...any) {
	s.warnMu.Lock()
	defer s.warnMu.Unlock()
	fmt.Fprintf(s.warn, format, args...)
}
