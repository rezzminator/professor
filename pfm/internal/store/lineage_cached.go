package store

import (
	"context"
	"sync"
)

// lineageCache is the cached rollouts' conversations as last resolved, at the
// index's write count seq, which a write to either index table moves.
type lineageCache struct {
	mu       sync.Mutex
	resolved bool
	seq      int64
	lineages []CodexLineage
	roots    map[string]string
}

// codexLineages resolves the indexed rollouts' conversations
// (ResolveCodexLineages), once per write count of a cached index. Its results
// are shared: a caller reads them and never writes.
func (s *Store) codexLineages(ctx context.Context) ([]CodexLineage, map[string]string, error) {
	_, lineages, roots, err := s.codexLineageRows(ctx)
	return lineages, roots, err
}

// CodexRollouts is Rollouts with the conversations they form.
func (s *Store) CodexRollouts(ctx context.Context) ([]Rollout, *CodexConversations, error) {
	rollouts, lineages, roots, err := s.codexLineageRows(ctx)
	if err != nil {
		return nil, nil, err
	}
	return rollouts, &CodexConversations{Lineages: lineages, Roots: roots}, nil
}

// codexLineageRows is codexLineages with the rollouts of the same read, which
// are the caller's own.
func (s *Store) codexLineageRows(
	ctx context.Context,
) (rollouts []Rollout, lineages []CodexLineage, roots map[string]string, err error) {
	if s.readOnly || s.rollouts == nil {
		rollouts, err = s.Rollouts(ctx)
		if err != nil {
			return nil, nil, nil, err
		}
		lineages, roots = ResolveCodexLineages(rollouts)
		return rollouts, lineages, roots, nil
	}
	rollouts, seq, err := s.rollouts.rowsAt(ctx, s.db, nil)
	if err != nil {
		return nil, nil, nil, err
	}
	cache := &s.lineages
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if !cache.resolved || cache.seq != seq {
		cache.lineages, cache.roots = ResolveCodexLineages(rollouts)
		cache.resolved, cache.seq = true, seq
	}
	return rollouts, cache.lineages, cache.roots, nil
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
	rollouts, _, roots, err := s.codexLineageRows(ctx)
	if err != nil {
		return nil, err
	}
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
