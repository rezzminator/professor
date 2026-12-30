package store

import (
	"context"
	"fmt"
)

// The omp_sessions index: one row per omp chat, read from its session file by internal/index, its one writer.

const ompSessionColumns = `
  id, path, size, mtime_ns, device, inode, parsed_offset, anchor, title, user_title, directory, parent_id, model,
  first_prompt, prompt_count, assistant_count, tokens_input, tokens_output, tokens_cache_read,
  tokens_cache_write, cost_nano_usd, time_created_ms, time_updated_ms, fault`

// fields are the session's columns in ompSessionColumns' order, to scan into.
func (session *OMPSession) fields() []any {
	return []any{
		&session.ID,
		&session.Path,
		&session.Size,
		&session.MTimeNS,
		&session.Device,
		&session.Inode,
		&session.ParsedOffset,
		&session.Anchor,
		&session.Title,
		&session.UserTitle,
		&session.Directory,
		&session.ParentID,
		&session.Model,
		&session.FirstPrompt,
		&session.PromptCount,
		&session.AssistantCount,
		&session.TokensInput,
		&session.TokensOutput,
		&session.TokensCacheRead,
		&session.TokensCacheWrite,
		&session.CostNanoUSD,
		&session.TimeCreatedMS,
		&session.TimeUpdatedMS,
		&session.Fault,
	}
}

// UpsertOMPSessions writes each session over the row of its id.
func (s *Store) UpsertOMPSessions(ctx context.Context, sessions []OMPSession) error {
	return s.Batch(ctx, len(sessions), func(tx *ImmediateTx, start, end int) error {
		for index := start; index < end; index++ {
			if err := tx.UpsertOMPSession(ctx, &sessions[index]); err != nil {
				return err
			}
		}
		return nil
	})
}

// UpsertOMPSession writes session over the row of its id.
func (tx *ImmediateTx) UpsertOMPSession(ctx context.Context, session *OMPSession) error {
	if session.ID == "" {
		return fmt.Errorf("upsert omp session %s: empty id", session.Path)
	}
	fields := session.fields()
	if _, err := tx.ExecContext(
		ctx,
		"INSERT OR REPLACE INTO omp_sessions ("+ompSessionColumns+") VALUES ("+placeholders(len(fields))+")",
		fields...,
	); err != nil {
		return fmt.Errorf("upsert omp session %q: %w", session.ID, err)
	}
	return nil
}

// DeleteOMPSessions deletes the rows of ids.
func (s *Store) DeleteOMPSessions(ctx context.Context, ids []string) error {
	return s.Batch(ctx, len(ids), func(tx *ImmediateTx, start, end int) error {
		for _, id := range ids[start:end] {
			if _, err := tx.ExecContext(ctx, "DELETE FROM omp_sessions WHERE id = ?", id); err != nil {
				return fmt.Errorf("delete omp session %q: %w", id, err)
			}
		}
		return nil
	})
}

// OMPSessions returns every indexed omp chat, newest activity first.
func (s *Store) OMPSessions(ctx context.Context) ([]OMPSession, error) {
	return queryRows(ctx, s.logged(),
		"SELECT "+ompSessionColumns+" FROM omp_sessions ORDER BY time_updated_ms DESC, id", "omp session",
		func(row rowScanner) (session OMPSession, err error) {
			err = row.Scan(session.fields()...)
			return session, err
		})
}
