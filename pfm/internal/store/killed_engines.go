package store

import (
	"context"
	"database/sql"
	"fmt"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// deriveEngines answers which engine owns an id from the index rather than from a
// stored column. The shared killed table is keyed by uuid alone, so the engine
// is read back out of whichever index table claims the id:
// a transcript uses engine.Claude, a rollout or lineage root uses engine.Codex,
// an OpenCode mirror row uses engine.OpenCode and an omp session engine.OMP. An id no table knows is an
// orphaned kill and keeps an empty engine, which
// compose reads as "killed whatever the engine".
func (s *Store) deriveEngines(
	ctx context.Context,
	ids []string,
) (map[string]pfmengine.ID, error) {
	engines := make(map[string]pfmengine.ID, len(ids))
	if len(ids) == 0 {
		return engines, nil
	}
	for start := 0; start < len(ids); start += BatchSize {
		end := min(start+BatchSize, len(ids))
		chunk := ids[start:end]
		if err := s.deriveEngineChunk(ctx, chunk, engines); err != nil {
			return nil, err
		}
	}
	return engines, nil
}

// cachedEngines answers as deriveEngines does, from the cached index tables: a
// fleet's thousands of kills cost one pass over rows already in memory instead
// of six index probes each.
func (s *Store) cachedEngines(ctx context.Context, ids []string) (map[string]pfmengine.ID, error) {
	engines := make(map[string]pfmengine.ID, len(ids))
	if len(ids) == 0 {
		return engines, nil
	}
	wanted := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		wanted[id] = struct{}{}
	}
	claim := func(id string, engine pfmengine.ID) {
		if _, killed := wanted[id]; !killed {
			return
		}
		if _, derived := engines[id]; !derived {
			engines[id] = engine
		}
	}
	transcripts, err := s.cachedTranscripts(ctx)
	if err != nil {
		return nil, err
	}
	for index := range transcripts {
		claim(transcripts[index].UUID, pfmengine.Claude)
	}
	rollouts, err := s.Rollouts(ctx)
	if err != nil {
		return nil, err
	}
	for index := range rollouts {
		claim(rollouts[index].ID, pfmengine.Codex)
		claim(rollouts[index].LineageRoot, pfmengine.Codex)
	}
	names, err := s.CxNames(ctx)
	if err != nil {
		return nil, err
	}
	for id := range names {
		claim(id, pfmengine.Codex)
	}
	for _, table := range []struct {
		engine      pfmengine.ID
		query, what string
	}{
		{pfmengine.OpenCode, "SELECT id FROM oc_sessions", "opencode session id"},
		{pfmengine.OMP, "SELECT id FROM omp_sessions", "omp session id"},
	} {
		sessions, err := queryRows(ctx, s.logged(), table.query, table.what,
			func(row rowScanner) (id string, err error) { err = row.Scan(&id); return id, err })
		if err != nil {
			return nil, err
		}
		for _, id := range sessions {
			claim(id, table.engine)
		}
	}
	return engines, nil
}

func (s *Store) deriveEngineChunk(
	ctx context.Context,
	ids []string,
	engines map[string]pfmengine.ID,
) (returnErr error) {
	marks := placeholders(len(ids))
	query := `
SELECT uuid, ? FROM transcripts WHERE uuid IN (` + marks + `)
UNION ALL
SELECT id, ? FROM rollouts WHERE id IN (` + marks + `)
UNION ALL
SELECT DISTINCT lineage_root, ? FROM rollouts WHERE lineage_root IN (` + marks + `)
UNION ALL
SELECT id, ? FROM cx_names WHERE id IN (` + marks + `)
UNION ALL
SELECT id, ? FROM oc_sessions WHERE id IN (` + marks + `)
UNION ALL
SELECT id, ? FROM omp_sessions WHERE id IN (` + marks + `)`
	// One bound id list per IN clause.
	arms := []pfmengine.ID{
		pfmengine.Claude, pfmengine.Codex, pfmengine.Codex, pfmengine.Codex, pfmengine.OpenCode, pfmengine.OMP,
	}
	arguments := make([]any, 0, (len(ids)+1)*len(arms))
	for _, id := range arms {
		arguments = append(arguments, string(id))
		for _, id := range ids {
			arguments = append(arguments, id)
		}
	}

	rows, err := s.logged().QueryContext(ctx, query, arguments...)
	if err != nil {
		return fmt.Errorf("derive killed chat engines: %w", err)
	}
	return sqlitedb.Each(
		rows,
		"iterate killed chat engines",
		"close killed chat engine rows",
		func(rows *sql.Rows) error {
			var id, engine string
			if err := rows.Scan(&id, &engine); err != nil {
				return fmt.Errorf("scan killed chat engine: %w", err)
			}
			engineID, err := pfmengine.Parse(engine)
			if err != nil {
				return fmt.Errorf("pfm.db row %s: %w", id, err)
			}
			// A transcript wins a collision, whatever order the union arms come
			// back in: SQL does not promise that order, and an id that resolved
			// one way this run and the other way next run would flicker a chat in
			// and out of the listing.
			_, alreadyDerived := engines[id]
			if engineID == pfmengine.Claude || !alreadyDerived {
				engines[id] = engineID
			}
			return nil
		},
	)
}
