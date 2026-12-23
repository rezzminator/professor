package store

import (
	"context"
	"errors"
	"fmt"
	"sort"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// CodexLineage is one user-visible Codex conversation. Newest supplies the
// row's path, project, size, and activity. PromptCount is the maximum
// cumulative user-prompt count across its rollout files, so merely creating a
// resumed sibling does not inflate the conversation's prompt count.
type CodexLineage struct {
	RootID      string
	Newest      Rollout
	PromptCount int64
	MemberIDs   []string
}

// ResolveCodexLineages returns stable conversation groups and a root lookup
// for every rollout, including non-user descendants used by parent chains.
func ResolveCodexLineages(
	rollouts []Rollout,
) ([]CodexLineage, map[string]string) {
	byID := make(map[string]*Rollout, len(rollouts))
	ids := make([]string, 0, len(rollouts))
	for index := range rollouts {
		rollout := &rollouts[index]
		if rollout.ID == "" {
			continue
		}
		byID[rollout.ID] = rollout
		ids = append(ids, rollout.ID)
	}
	sort.Strings(ids)

	roots := make(map[string]string, len(byID))
	for _, id := range ids {
		resolveCodexRoot(id, byID, roots)
	}

	groups := make(map[string]*CodexLineage)
	for index := range rollouts {
		rollout := &rollouts[index]
		if !rollout.UserThread || rollout.ID == "" {
			continue
		}
		root := roots[rollout.ID]
		if root == "" {
			root = rollout.ID
		}
		lineage := groups[root]
		if lineage == nil {
			lineage = &CodexLineage{RootID: root}
			groups[root] = lineage
		}
		lineage.MemberIDs = append(lineage.MemberIDs, rollout.ID)
		if rollout.PromptCount > lineage.PromptCount {
			lineage.PromptCount = rollout.PromptCount
		}
		if lineage.Newest.ID == "" ||
			rollout.MTimeNS > lineage.Newest.MTimeNS ||
			(rollout.MTimeNS == lineage.Newest.MTimeNS &&
				rollout.ID > lineage.Newest.ID) {
			lineage.Newest = *rollout
		}
	}

	rootIDs := make([]string, 0, len(groups))
	for root := range groups {
		rootIDs = append(rootIDs, root)
	}
	sort.Strings(rootIDs)
	lineages := make([]CodexLineage, 0, len(rootIDs))
	for _, root := range rootIDs {
		lineage := groups[root]
		sort.Strings(lineage.MemberIDs)
		lineage.Newest.LineageRoot = root
		lineage.Newest.PromptCount = lineage.PromptCount
		lineages = append(lineages, *lineage)
	}
	return lineages, roots
}

func resolveCodexRoot(
	start string,
	byID map[string]*Rollout,
	roots map[string]string,
) string {
	if root := roots[start]; root != "" {
		return root
	}
	path := make([]string, 0, 4)
	positions := make(map[string]int)
	current := start
	root := ""
	for {
		if known := roots[current]; known != "" {
			root = known
			break
		}
		if position, cycle := positions[current]; cycle {
			root = current
			for _, id := range path[position:] {
				if id < root {
					root = id
				}
			}
			break
		}
		positions[current] = len(path)
		path = append(path, current)

		rollout, found := byID[current]
		if !found {
			root = current
			break
		}
		next := lineageParent(rollout)
		if next == "" {
			root = current
			break
		}
		current = next
	}
	for _, id := range path {
		roots[id] = root
	}
	return root
}

func lineageParent(rollout *Rollout) string {
	if rollout.SessionID != "" {
		if rollout.SessionID == rollout.ID {
			return ""
		}
		return rollout.SessionID
	}
	if rollout.ParentThread != "" && rollout.ParentThread != rollout.ID {
		return rollout.ParentThread
	}
	return ""
}

func initialLineageRoot(rollout Rollout) string {
	if rollout.LineageRoot != "" {
		return rollout.LineageRoot
	}
	if rollout.SessionID != "" {
		return rollout.SessionID
	}
	if rollout.ParentThread != "" {
		return rollout.ParentThread
	}
	return rollout.ID
}

// CodexLineages is a set of rollouts' conversations resolved (ResolveCodexLineages).
type CodexLineages struct {
	Lineages []CodexLineage
	// Roots is every rollout's conversation root by its id.
	Roots map[string]string
}

// RolloutsResolved is Rollouts with their conversations, resolved once per
// state of the cached table. The conversations are shared: never written.
func (s *Store) RolloutsResolved(ctx context.Context) ([]Rollout, *CodexLineages, error) {
	if s.readOnly || s.rollouts == nil {
		rollouts, err := s.Rollouts(ctx)
		if err != nil {
			return nil, nil, err
		}
		lineages, roots := ResolveCodexLineages(rollouts)
		return rollouts, &CodexLineages{lineages, roots}, nil
	}
	rollouts, seq, err := s.rollouts.rows(ctx, s.db, nil)
	if err != nil {
		return nil, nil, err
	}
	s.lineageMu.Lock()
	defer s.lineageMu.Unlock()
	if s.lineages == nil || s.lineageSeq != seq {
		lineages, roots := ResolveCodexLineages(rollouts)
		s.lineages, s.lineageSeq = &CodexLineages{lineages, roots}, seq
	}
	return rollouts, s.lineages, nil
}

// codexLineages is RolloutsResolved for a reader of the conversations alone.
func (s *Store) codexLineages(ctx context.Context) ([]CodexLineage, map[string]string, error) {
	_, resolved, err := s.RolloutsResolved(ctx)
	if err != nil {
		return nil, nil, err
	}
	return resolved.Lineages, resolved.Roots, nil
}

// CodexLineage returns the conversation containing id.
func (s *Store) CodexLineage(
	ctx context.Context,
	id string,
) (CodexLineage, bool, error) {
	lineages, roots, err := s.codexLineages(ctx)
	if err != nil {
		return CodexLineage{}, false, err
	}
	root := roots[id]
	if root == "" {
		root = id
	}
	for index := range lineages {
		lineage := &lineages[index]
		if lineage.RootID == root {
			return *lineage, true, nil
		}
	}
	return CodexLineage{}, false, nil
}

// RolloutLineage returns all indexed files in id's conversation.
func (s *Store) RolloutLineage(
	ctx context.Context,
	id string,
) ([]Rollout, error) {
	rollouts, resolved, err := s.RolloutsResolved(ctx)
	if err != nil {
		return nil, err
	}
	roots := resolved.Roots
	root := roots[id]
	if root == "" {
		root = id
	}
	family := make([]Rollout, 0)
	for index := range rollouts {
		rollout := &rollouts[index]
		if roots[rollout.ID] == root {
			family = append(family, *rollout)
		}
	}
	return family, nil
}

// ReconcileCodexLineageRoots refreshes denormalized roots after an index pass.
func (s *Store) ReconcileCodexLineageRoots(ctx context.Context) error {
	rollouts, resolved, err := s.RolloutsResolved(ctx)
	if err != nil {
		return err
	}
	roots := resolved.Roots
	updates := make([]Rollout, 0)
	for index := range rollouts {
		rollout := &rollouts[index]
		root := roots[rollout.ID]
		if root != "" && root != rollout.LineageRoot {
			rollout.LineageRoot = root
			updates = append(updates, *rollout)
		}
	}
	return s.Batch(ctx, len(updates), func(
		tx *ImmediateTx,
		start, end int,
	) error {
		for index := range updates[start:end] {
			rollout := &updates[start+index]
			if _, err := tx.ExecContext(
				ctx,
				"UPDATE rollouts SET lineage_root=? WHERE id=?",
				rollout.LineageRoot,
				rollout.ID,
			); err != nil {
				return fmt.Errorf(
					"update rollout %q lineage root: %w",
					rollout.ID,
					err,
				)
			}
		}
		return nil
	})
}

// migrateCodexLineageKills denormalizes every rollout's lineage root and
// collapses the v1 per-rollout Codex kills onto that root, keeping the newest
// killed_at. The merged row's baseline_prompts is NULL because these are
// explicit permanent kills, so lineage repair must not invent /clear state.
func (s *Store) migrateCodexLineageKills(
	ctx context.Context,
	tx *ImmediateTx,
) error {
	rollouts, err := queryRollouts(ctx, tx)
	if err != nil {
		return err
	}
	_, roots := ResolveCodexLineages(rollouts)
	for index := range rollouts {
		rollout := &rollouts[index]
		root := roots[rollout.ID]
		if root == "" {
			root = initialLineageRoot(*rollout)
		}
		if _, err := tx.ExecContext(
			ctx,
			"UPDATE rollouts SET lineage_root=? WHERE id=?",
			root,
			rollout.ID,
		); err != nil {
			return err
		}
	}

	rows, err := tx.QueryContext(ctx, `
SELECT id, engine, hidden_at, baseline_prompts
FROM hidden
WHERE engine='cx'
ORDER BY id`)
	if err != nil {
		return err
	}
	kills := make([]Killed, 0)
	for rows.Next() {
		killed, err := scanKilled(rows)
		if err != nil {
			// The unreadable row stays where it is, a per-rollout kill: one bad
			// row never costs the migration or its siblings.
			s.warningf("WARNING: pfm left one unreadable Codex kill in %s uncollapsed: %v\n", s.path, err)
			continue
		}
		kills = append(kills, killed)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}

	type migratedKill struct {
		killed Killed
		ids    []string
	}
	migrated := make(map[string]*migratedKill)
	for _, killed := range kills {
		root := roots[killed.ID]
		if root == "" {
			continue
		}
		target := migrated[root]
		if target == nil {
			target = &migratedKill{killed: Killed{
				ID:       root,
				Engine:   pfmengine.Codex,
				KilledAt: killed.KilledAt,
			}}
			migrated[root] = target
		}
		target.ids = append(target.ids, killed.ID)
		if killed.KilledAt > target.killed.KilledAt {
			target.killed.KilledAt = killed.KilledAt
		}
	}
	for _, target := range migrated {
		for _, id := range target.ids {
			if _, err := tx.ExecContext(
				ctx,
				"DELETE FROM hidden WHERE engine='cx' AND id=?",
				id,
			); err != nil {
				return err
			}
		}
		if err := tx.UpsertKilled(ctx, target.killed); err != nil {
			return err
		}
	}
	return nil
}

func queryRollouts(
	ctx context.Context,
	db queryExecer,
) (rollouts []Rollout, returnErr error) {
	rows, err := db.QueryContext(
		ctx,
		"SELECT "+rolloutColumns+" FROM rollouts ORDER BY id",
	)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := rows.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close rollout rows: %w", err))
		}
	}()
	rollouts = make([]Rollout, 0)
	for rows.Next() {
		rollout, err := scanRollout(rows)
		if err != nil {
			return nil, err
		}
		rollouts = append(rollouts, rollout)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return rollouts, nil
}
