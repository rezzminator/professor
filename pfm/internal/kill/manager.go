package kill

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// New constructs a manager from the already-open fleet store.
func New(database *store.Store, dependencies Dependencies) (*Manager, error) {
	if database == nil {
		return nil, errors.New("kill store is nil")
	}
	resolved := dependencies.Paths
	if resolved.Home == "" {
		var err error
		resolved, err = paths.Resolve()
		if err != nil {
			return nil, fmt.Errorf("resolve kill paths: %w", err)
		}
	}
	proc := dependencies.ProcFS
	if proc == nil {
		proc = gather.NewProcFS(resolved.ProcRoot)
	}
	tmux := dependencies.Tmux
	if tmux == nil {
		tmux = TmuxKiller{}
	}
	now := dependencies.Now
	if now == nil {
		now = clock.Real.Now
	}
	spawner := dependencies.Spawner
	if spawner == nil {
		spawner = CommandSpawner{
			Executable: dependencies.Executable,
			ConfigPath: dependencies.ConfigPath,
			LogDir:     resolved.SIDDir,
			Runner:     dependencies.Runner,
		}
	}
	codexHomes := dependencies.CodexHomes
	if codexHomes == nil {
		codexHomes = append([]string(nil), resolved.Roots[pfmengine.Codex]...)
	} else {
		codexHomes = append([]string{}, codexHomes...)
	}
	log := dependencies.Log
	if log == nil {
		log = os.Stderr
	}
	identifier := dependencies.Identifier
	if identifier == nil {
		var err error
		identifier, err = resolve.NewWhoami(resolve.WhoamiDependencies{})
		if err != nil {
			return nil, fmt.Errorf("construct kill identity resolver: %w", err)
		}
	}
	return &Manager{
		identifier:    identifier,
		resolveTarget: dependencies.ResolveTarget,
		log:           log,
		database:      database,
		proc:          proc,
		tmux:          tmux,
		spawner:       spawner,
		now:           now,
		paths: resolvedPaths{
			home:       resolved.Home,
			sidDir:     resolved.SIDDir,
			codexHomes: codexHomes,
			tmuxDir:    resolved.TmuxDir,
		},
		clock: dependencies.Clock,
	}, nil
}

// Kill records a permanent kill and starts the detached exit finisher
// whenever the target resolves to a live tmux pane — hiding a live chat
// always ends it, because a hidden row left running is a chat nobody can see
// but that still holds its pane, its socket, and its viewport tab. Exit is
// the explicit form of the same choreography for a target this call cannot
// see is live on its own (a resolved socket/pane the caller already vouches
// for): it still errors when no live address resolves at all. The kill lifts
// only on an explicit unkill, so no prompt baseline is recorded.
func (manager *Manager) Kill(
	ctx context.Context,
	request Request,
) (target Target, err error) {
	trail := killTrail(ctx)
	defer func() { killed(trail, requestShape(request), err) }()
	var self resolve.Identity
	if request.Self {
		identifier := request.Identifier
		if identifier == nil {
			identifier = manager.identifier
		}
		self, err = identifier.Identify(ctx)
		if err != nil {
			return Target{}, fmt.Errorf("identify kill caller: %w", err)
		}
		if self.Engine == string(pfmengine.OpenCode) {
			return Target{}, fmt.Errorf("self-kill is not supported for OpenCode chats (socket %s): "+
				"OpenCode exports no session id, so this pane cannot name itself — "+
				"kill it by name or id from another chat", self.SocketName)
		}
		if self.Backend == herdrBackend {
			request.ID, request.SocketName, request.PaneID = self.ID, self.SocketPath, self.Pane
		}
	}
	target, native, err := manager.nativeTarget(ctx, &request)
	if err != nil {
		return Target{}, err
	}
	if !native && !request.Self && request.ID != "" && filepath.IsAbs(request.SocketName) {
		// A Herdr address (a tmux socket name is never absolute) no live seat
		// owns, such as a lost seat's row: nothing pfm proves is there to end,
		// so the kill only hides the chat.
		request.SocketName, request.PaneID = "", ""
	}
	switch {
	case native:
		// The durable seat supplies identity and address before the index exists.
	case request.Self:
		if manager.resolveTarget != nil && (self.ID == "" || self.Engine == string(pfmengine.Codex)) {
			projected, projectErr := manager.resolveTarget(ctx, self)
			if projectErr != nil {
				return Target{}, fmt.Errorf("resolve kill caller target: %w", projectErr)
			}
			if projected.ID != "" {
				self.ID = projected.ID
			}
			if projected.Engine != "" {
				self.Engine = string(projected.Engine)
			}
			if request.RolloutPath == "" {
				request.RolloutPath = projected.DataPath
			}
		}
		if self.ID == "" {
			seats, lookupErr := manager.database.Shared().Seats(ctx)
			if lookupErr != nil {
				return Target{}, fmt.Errorf("read kill caller target: %w", lookupErr)
			}
			matches := 0
			for index := range seats {
				seat := &seats[index]
				if seat.Backend != "tmux" || seat.State != liveSeatState ||
					seat.TmuxSocket != self.SocketPath && seat.TmuxSocket != self.SocketName ||
					seat.TmuxPane != self.Pane {
					continue
				}
				matches++
				self.ID, self.Engine = seat.SessionID, seat.Engine
			}
			if matches != 1 || self.ID == "" {
				return Target{}, fmt.Errorf(
					"kill caller pane %s on %s has no unique registered conversation",
					self.Pane,
					self.SocketPath,
				)
			}
		}
		target, err = manager.lookupTarget(ctx, self.ID, pfmengine.ID(self.Engine), request.RolloutPath)
		if err == nil {
			target.SocketPath, target.SocketName, target.PaneID = self.SocketPath, self.SocketName, self.Pane
		}
	case request.ID != "":
		target, err = manager.lookupTarget(ctx, request.ID, request.Engine, request.RolloutPath)
	case request.SocketName != "" && request.PaneID != "":
		// A live seat that resolved by name but carries no session id: the
		// socket name stands in as the key, an address with no identity behind
		// it (AddressOnly), so the pane closes and nothing is recorded.
		target = Target{Engine: request.Engine, ID: request.SocketName}
	default:
		err = errors.New("kill requires --self, an id, or a resolved live address")
	}
	if err != nil {
		return Target{}, err
	}
	if !native && (request.SocketName != "" || request.PaneID != "") {
		if request.SocketName == "" || request.PaneID == "" {
			return Target{}, errors.New("resolved live address requires socket and pane")
		}
		if filepath.Base(request.SocketName) != request.SocketName {
			return Target{}, errors.New("resolved socket name must not contain a path")
		}
		target.SocketName = request.SocketName
		target.SocketPath = filepath.Join(manager.paths.tmuxDir, request.SocketName)
		target.PaneID = request.PaneID
	}
	if request.Exit && (target.SocketPath == "" || target.PaneID == "") {
		return Target{}, errors.New("--exit requires a live --self tmux pane")
	}
	live := target.SocketPath != "" && target.PaneID != ""
	spawn := request.Exit || live
	// Whatever can fail before the launch without a side effect (the
	// finisher's log) fails here, while nothing has changed yet.
	if spawn {
		if err := manager.spawner.Prepare(ExitArgs(target)); err != nil {
			return Target{}, err
		}
	}

	// The row, the finisher launch and a rollback are one commit section: the
	// hook deadline that closes the gate refuses a Kill that has not begun and
	// never cuts one in half, so the process cannot exit between the row and
	// its finisher. The row write still runs under the deadline (a busy store
	// waits seconds, and an uncommitted row leaves nothing to finish); once the
	// row is written, the launch and its rollback run on committed, which the
	// deadline cannot cancel.
	committed := ctx
	if spawn || !AddressOnly(target) {
		end, ok := deps.BeginCommit(ctx)
		if !ok {
			return Target{}, errors.New(
				"the hook deadline passed before the chat was ended; nothing was written",
			)
		}
		defer end()
		committed = context.WithoutCancel(ctx)
	}
	// A seat with no id, or keyed on its own socket name, has no identity to
	// tombstone: the key names where the chat is, not which chat it is, and it
	// stops meaning anything the moment the seat's session is pinned down. The
	// composer already refuses to apply such a kill (compose.applyKill), so
	// writing one only leaves a row nobody can unkill. The pane still closes
	// below.
	rollbackRevision := ""
	if !AddressOnly(target) {
		// The write itself decides rollback ownership atomically: only an insert,
		// never an existing kill, including one that raced this request.
		revision, err := manager.database.KillWithRevision(ctx, store.Killed{
			ID:       target.ID,
			Engine:   target.Engine,
			KilledAt: manager.now().Unix(),
		})
		if err != nil {
			return Target{}, err
		}
		rollbackRevision = revision
	}

	if spawn {
		if err := manager.spawner.Spawn(committed, ExitArgs(target)); err != nil {
			return Target{}, manager.rollBackKill(committed, target.ID, rollbackRevision, err)
		}
	}
	return target, nil
}

// rollBackKill undoes the kill row a failed finisher launch left behind, so
// the chat is not hidden with its pane still open — only when this call
// created the row. A rollback that fails too names both failures and says
// the chat is hidden with its pane still open. The rollback outlives a
// cancelled request: a launch cancelled with its caller must not leave the
// row behind.
func (manager *Manager) rollBackKill(ctx context.Context, id, revision string, launchErr error) error {
	if revision == "" {
		return launchErr
	}
	if _, err := manager.database.UnkillIfRevision(context.WithoutCancel(ctx), id, revision); err != nil {
		return fmt.Errorf(
			"%w; roll back the kill row of %s: %w — the chat is hidden with its pane still open; run pfm chat unkill %s",
			launchErr,
			id,
			err,
			id,
		)
	}
	return launchErr
}

// KillCleared records a prompt-baseline kill only when id is already an
// indexed Claude fleet chat. The SessionEnd hook supplies the id directly;
// no tmux or cwd guess may turn an ordinary bare Claude session into a fleet
// kill.
func (manager *Manager) KillCleared(
	ctx context.Context,
	id string,
) (target Target, found bool, err error) {
	trail := killTrail(ctx)
	defer func() { cleared(trail, found, err) }()
	if id == "" {
		return Target{}, false, nil
	}
	transcript, found, err := manager.database.Transcript(ctx, id)
	if err != nil || !found {
		return Target{}, false, err
	}
	baseline := transcript.PromptCount
	if err := manager.database.Kill(ctx, store.Killed{
		ID: id, Engine: pfmengine.Claude, KilledAt: manager.now().Unix(),
		BaselinePrompts: &baseline,
	}); err != nil {
		return Target{}, false, err
	}
	return Target{
		Engine: pfmengine.Claude, ID: id, DataPath: transcript.Path,
	}, true, nil
}

// Unkill removes one kill through the store's non-fatal busy policy.
//
// A Codex kill is not always keyed on the id this call receives: the live
// process can expose a resumed CHILD rollout id, while every id
// the picker shows the user is the lineage ROOT — compose keys every Codex
// row on it (composer.rolloutRow). Resolving id to the root and unhiding
// only that key would leave a child-keyed kill standing: the row would come
// right back killed (composer.killedMatch, store.codexLineageKilled both
// check every member). So every id in the lineage is unkilled, root and
// members alike; the shared store reports whether each id carried a kill.
func (manager *Manager) Unkill(ctx context.Context, id string) (bool, error) {
	if id == "" {
		return false, errors.New("unkill id is empty")
	}
	if _, found, err := manager.database.Transcript(ctx, id); err != nil {
		return false, err
	} else if !found {
		if lineage, found, err := manager.database.CodexLineage(
			ctx,
			id,
		); err != nil {
			return false, err
		} else if found {
			return manager.unkillLineage(ctx, lineage)
		}
	}
	return manager.database.Unkill(ctx, id)
}

// UnkillResumed lifts the kill on a thread its engine just resumed under its
// own id: a chat that is live again is no longer killed, whichever route
// reopened it. It reports whether a kill was standing.
func (manager *Manager) UnkillResumed(ctx context.Context, id string) (removed bool, err error) {
	trail := resumeTrail(ctx)
	defer func() { resumed(trail, removed, err) }()
	return manager.Unkill(ctx, id)
}

// unkillLineage clears every id in a Codex resume lineage, root and members
// alike — see Unkill's own comment for why the root alone is not enough.
func (manager *Manager) unkillLineage(
	ctx context.Context,
	lineage store.CodexLineage,
) (bool, error) {
	removed, err := manager.database.Unkill(ctx, lineage.RootID)
	if err != nil {
		return false, err
	}
	for _, member := range lineage.MemberIDs {
		if member == lineage.RootID {
			continue
		}
		memberRemoved, err := manager.database.Unkill(ctx, member)
		if err != nil {
			return removed, err
		}
		removed = removed || memberRemoved
	}
	return removed, nil
}

// Killed returns every current kill in stable ID order.
func (manager *Manager) Killed(ctx context.Context) ([]store.Killed, error) {
	return manager.database.KilledChats(ctx)
}

// lookupTarget resolves the chat a kill is aimed at. engine is the caller's
// own answer to "which engine?", supplied only by a caller holding the row;
// rolloutPath is that same caller's own answer to "which file?" for a Codex
// id, used only to resolve an UNINDEXED lineage member to its root before
// falling back to naming the member's own (wrong) id.
func (manager *Manager) lookupTarget(
	ctx context.Context,
	id string,
	engine pfmengine.ID,
	rolloutPath string,
) (Target, error) {
	transcript, found, err := manager.database.Transcript(ctx, id)
	if err != nil {
		return Target{}, err
	}
	if found {
		return Target{
			Engine:   pfmengine.Claude,
			ID:       id,
			DataPath: transcript.Path,
		}, nil
	}
	lineage, found, err := manager.database.CodexLineage(ctx, id)
	if err != nil {
		return Target{}, err
	}
	if found {
		return Target{
			Engine:   pfmengine.Codex,
			ID:       lineage.RootID,
			DataPath: lineage.Newest.Path,
		}, nil
	}
	if engine == pfmengine.Codex {
		if target, resolved := manager.resolveUnindexedCodexParent(ctx, rolloutPath); resolved {
			return target, nil
		}
	}
	if engine != "" {
		// A LIVE agent, almost always: its row is composed straight from the
		// running process, so the picker shows it long before its transcript
		// reaches the index — and the index is what the two lookups above ask.
		// Refusing here is what made ⌃X on an agent row a silent no-op. The
		// shared killed store is keyed by uuid alone and derives the engine
		// back out of the index, so the agent's own session uuid is the whole
		// key this kill needs.
		return Target{Engine: engine, ID: id}, nil
	}
	return Target{}, fmt.Errorf("chat %q is not indexed", id)
}

func (manager *Manager) codexTarget(
	ctx context.Context,
	id, fallbackPath string,
) (Target, error) {
	lineage, found, err := manager.database.CodexLineage(ctx, id)
	if err != nil {
		return Target{}, err
	}
	if !found {
		if target, resolved := manager.resolveUnindexedCodexParent(ctx, fallbackPath); resolved {
			return target, nil
		}
		return Target{
			Engine:   pfmengine.Codex,
			ID:       id,
			DataPath: fallbackPath,
		}, nil
	}
	path := lineage.Newest.Path
	if path == "" {
		path = fallbackPath
	}
	return Target{
		Engine:   pfmengine.Codex,
		ID:       lineage.RootID,
		DataPath: path,
	}, nil
}
