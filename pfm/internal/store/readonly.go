package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// OpenWithoutMigrating opens both databases for a diagnostic — pfm doctor —
// read-only (mode=ro): it never creates, initializes or migrates either file,
// so a newer build's doctor leaves an older installed pfm the databases it can
// still read; only a read-write Open migrates. The cache half must sit at
// this build's schema: a missing or empty file returns fleetdb.ErrAbsent and
// another version a *fleetdb.SchemaMismatchError, each with a nil Store. The
// shared half's absence or mismatch rides SharedDegraded, as an unopenable
// shared store does for Open.
func OpenWithoutMigrating(ctx context.Context, options ...OpenOption) (*Store, error) {
	resolved, settings, err := resolveOpen(options)
	if err != nil {
		return nil, err
	}
	db, err := fleetdb.OpenReadOnlyAtSchema(ctx, "cache", resolved.CacheDB, SchemaVersion)
	if err != nil {
		return nil, err
	}
	return &Store{
		db:       db,
		state:    fleetdb.OpenSharedStateReadOnly(ctx, resolved),
		path:     resolved.CacheDB,
		readOnly: true,
		warn:     settings.warn,
		clock:    settings.clock,
	}, nil
}

// ChatCwds is every working directory the cache database recorded for a
// Claude transcript or a Codex rollout.
func (s *Store) ChatCwds(ctx context.Context) ([]string, error) {
	var cwds []string
	transcripts, err := s.Transcripts(ctx)
	if err != nil {
		return nil, fmt.Errorf("read transcripts: %w", err)
	}
	for index := range transcripts {
		cwds = append(cwds, transcripts[index].CWD)
	}
	rollouts, err := s.Rollouts(ctx)
	if err != nil {
		return cwds, fmt.Errorf("read rollouts: %w", err)
	}
	for index := range rollouts {
		cwds = append(cwds, rollouts[index].CWD)
	}
	return cwds, nil
}

// ReadChatCwds opens the cache read-only, as doctor does, for ChatCwds. A
// cache never created holds no chat: nil, nil; any other failure is an error,
// never an empty list.
func ReadChatCwds(ctx context.Context, options ...OpenOption) (cwds []string, returnErr error) {
	database, err := OpenWithoutMigrating(ctx, options...)
	if errors.Is(err, fleetdb.ErrAbsent) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open the chat index: %w", err)
	}
	defer func() {
		if closeErr := database.Close(); closeErr != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close the chat index: %w", closeErr))
		}
	}()
	return database.ChatCwds(ctx)
}
