package kill

import (
	"context"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	fleetindex "github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/tmux"
)

// CodexPaneBinding returns the last Codex thread observed in one immutable
// tmux pane. Codex starts a new thread in the same pane for /clear, so this is
// the only unambiguous way to identify the pane's CURRENT thread without
// guessing from a shared cwd or a process birth time that never moves —
// AdvanceCodexPane is the sole writer, kept current by
// fleet.ReconcileCodexPanes on every gather pass.
func (manager *Manager) CodexPaneBinding(
	ctx context.Context,
	socket, pane string,
) (string, bool, error) {
	key, ok := codexPaneBindingKey(socket, pane)
	if !ok {
		return "", false, nil
	}
	return manager.database.Meta(ctx, key)
}

// CodexPaneBound adapts CodexPaneBinding to store.CodexPaneBound's shape over
// ctx, for wiring a rollout-less live-process resolver's bound-pane priority
// (store.NewCodexThreadResolverRoots). It swallows a genuine store error into
// "no binding" rather than failing the live-scan identity resolve outright —
// the same "an unresolved id is not a failure" tradeoff resolve.CodexThreadID's
// own fallback chain already makes for every other rung; a store outage still
// surfaces loudly through every OTHER read the caller depends on in the same
// pass.
func (manager *Manager) CodexPaneBound(ctx context.Context) store.CodexPaneBound {
	return func(socket, pane string) (string, bool) {
		id, found, err := manager.CodexPaneBinding(ctx, socket, pane)
		if err != nil {
			return "", false
		}
		return id, found
	}
}

// AdvanceCodexPane moves one live Codex pane's binding to threadID and
// reports what it was bound to before this write. Unlike the write-once
// SeedCodexPane this replaces, the binding MOVES on every pass: the pane's
// status line is the only thing that knows a /clear happened (#1), and a
// changed binding — previous non-empty, new different — IS that signal
// (fleet.ReconcileCodexPanes, #3). changed is false only when the pane's
// observed thread already matches the stored binding.
func (manager *Manager) AdvanceCodexPane(
	ctx context.Context,
	socket, pane, threadID string,
) (previous string, changed bool, err error) {
	key, ok := codexPaneBindingKey(socket, pane)
	if !ok || threadID == "" {
		return "", false, nil
	}
	current, found, err := manager.database.Meta(ctx, key)
	if err != nil {
		return "", false, fmt.Errorf("read Codex pane binding: %w", err)
	}
	if found && current == threadID {
		return current, false, nil
	}
	if err := manager.database.SetMeta(ctx, key, threadID); err != nil {
		return "", false, fmt.Errorf("advance Codex pane binding: %w", err)
	}
	return current, true, nil
}

// KillClearedCodex records a prompt-baseline kill on the visible lineage root
// for an already indexed Codex thread. It never guesses an id: the caller
// (fleet.ReconcileCodexPanes) supplies the previous pane binding. Retirement
// must succeed before that binding advances, so failures remain retryable.
func (manager *Manager) KillClearedCodex(
	ctx context.Context,
	id string,
) (target Target, found bool, err error) {
	trail := killTrail(ctx)
	defer func() { cleared(trail, found, err) }()
	if id == "" {
		return Target{}, false, nil
	}
	if err := fleetindex.RefreshCodexLineage(ctx, manager.database, id); err != nil {
		return Target{}, false, err
	}
	lineage, found, err := manager.database.CodexLineage(ctx, id)
	if err != nil || !found {
		return Target{}, false, err
	}
	baseline := lineage.PromptCount
	if err := manager.database.Kill(ctx, store.Killed{
		ID: lineage.RootID, Engine: pfmengine.Codex, KilledAt: manager.now().Unix(),
		BaselinePrompts: &baseline,
	}); err != nil {
		return Target{}, false, err
	}
	return Target{
		Engine: pfmengine.Codex, ID: lineage.RootID, DataPath: lineage.Newest.Path,
	}, true, nil
}

// ForgetCodexPane erases one pane's binding.
//
// It exists for the one binding that cannot possibly be true: a pane bound to
// a thread a /clear already retired. That state never heals on its own,
// because from then on the pane shows a NAME and a name is not allowed to move
// a binding. Erasing it returns the pane to "unbound", which is honest — pfm
// genuinely does not know what that pane runs — and lets the next observation
// of its own screen re-seat it.
func (manager *Manager) ForgetCodexPane(ctx context.Context, socket, pane string) error {
	key, ok := codexPaneBindingKey(socket, pane)
	if !ok {
		return nil
	}
	if err := manager.database.DeleteMeta(ctx, key); err != nil {
		return fmt.Errorf("forget Codex pane binding: %w", err)
	}
	return nil
}

// PruneCodexPanes erases every binding whose tmux server under tmuxDir is gone and whose socket no live
// pane names: a socket name is never used again, so nothing else would remove the row. An undecodable key
// stays for doctor to name.
func (manager *Manager) PruneCodexPanes(ctx context.Context, tmuxDir string, live []gather.ProbePane) error {
	bindings, err := manager.CodexPaneBindings(ctx)
	if err != nil {
		return err
	}
	listed := make(map[string]bool, len(live))
	for index := range live {
		listed[live[index].Socket] = true
	}
	for _, binding := range bindings {
		if binding.Socket == "" || listed[binding.Socket] ||
			!tmux.NothingListens(ctx, filepath.Join(tmuxDir, binding.Socket)) {
			continue
		}
		if err := manager.ForgetCodexPane(ctx, binding.Socket, binding.PaneID); err != nil {
			return err
		}
	}
	return nil
}

// CodexPaneBinding is one pane binding decoded back to the address it names.
type CodexPaneBinding struct {
	Socket   string
	PaneID   string
	ThreadID string
}

// CodexPaneBindings returns every Codex pane binding the store holds.
//
// One binding read alone can never look wrong — it is just a string. The
// defects this table exists to expose are RELATIONS between bindings: two
// panes pointing at one thread, or a pane pointing at a thread a clear already
// retired. Auditing that needs the whole family at once, which is why this
// exists beside the single-key CodexPaneBinding rather than inside it.
//
// A key that will not decode is returned with an empty Socket rather than
// dropped: a binding pfm cannot address is a defect to report, not a row to
// quietly lose.
func (manager *Manager) CodexPaneBindings(ctx context.Context) ([]CodexPaneBinding, error) {
	values, err := manager.database.MetaPrefix(ctx, codexPaneBindingPrefix)
	if err != nil {
		return nil, fmt.Errorf("read Codex pane bindings: %w", err)
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	bindings := make([]CodexPaneBinding, 0, len(keys))
	for _, key := range keys {
		socket, pane := decodeCodexPaneBindingKey(key)
		bindings = append(bindings, CodexPaneBinding{
			Socket: socket, PaneID: pane, ThreadID: values[key],
		})
	}
	return bindings, nil
}

func decodeCodexPaneBindingKey(key string) (socket, pane string) {
	address, err := base64.RawURLEncoding.DecodeString(
		strings.TrimPrefix(key, codexPaneBindingPrefix),
	)
	if err != nil {
		return "", ""
	}
	socket, pane, found := strings.Cut(string(address), "\x00")
	if !found {
		return "", ""
	}
	return socket, pane
}

const codexPaneBindingPrefix = "codex_clear_pane_"

func codexPaneBindingKey(socket, pane string) (string, bool) {
	socket = filepath.Base(strings.TrimSpace(socket))
	pane = strings.TrimSpace(pane)
	if socket == "" || socket == "." || pane == "" {
		return "", false
	}
	address := base64.RawURLEncoding.EncodeToString([]byte(socket + "\x00" + pane))
	return codexPaneBindingPrefix + address, true
}
