package fleet

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"sync"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/kill"
	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// Warn reports one tmux probe warning raised during a gather pass. One-shot
// callers print immediately through PrintWarn; the interactive picker buffers
// instead, because Bubble Tea owns the tty while it runs and a warning written
// straight to stderr mid-refresh lands on top of its alt-screen frame.
type Warn func(warning string)

// PrintWarn reports a warning immediately on stderr.
func PrintWarn(stderr io.Writer) Warn {
	return func(warning string) {
		fmt.Fprintf(stderr, "pfm: tmux probe warning: %s\n", warning)
	}
}

// KillFinisherRunner is the deps.Runner every kill manager built from
// KillDependencies launches its detached finisher through; nil is the real
// runner. A test binary sets it: os.Executable there is the test binary, not
// pfm, so a real start would run the suite's binary as the finisher.
var KillFinisherRunner deps.Runner

// KillDependencies is the kill manager's view of the runtime: the fleet's
// paths, both engines' roots, the config the exit choreography reads, and
// the runner its finisher starts through.
func KillDependencies(runtime pfmconfig.Runtime) kill.Dependencies {
	return kill.Dependencies{
		Paths:       runtime.Paths,
		ClaudeRoots: append([]string(nil), runtime.Paths.Roots[pfmengine.Claude]...),
		CodexHomes:  runtime.Config.CodexHomes(),
		ConfigPath:  runtime.Config.Path,
		Runner:      KillFinisherRunner,
	}
}

// openCodeProbeSessions projects the indexed OpenCode sessions onto the probe
// layer's own row shape. gather must not import store — the live probe has no
// business opening a database — so the mapping happens here, at the one place
// that already holds both.
func openCodeProbeSessions(sessions []store.OpenCodeSession) []gather.OpenCodeSession {
	probe := make([]gather.OpenCodeSession, 0, len(sessions))
	for index := range sessions {
		session := sessions[index]
		probe = append(probe, gather.OpenCodeSession{
			ID:            session.ID,
			Title:         session.Title,
			Directory:     session.Directory,
			TimeCreatedMS: session.TimeCreatedMS,
		})
	}
	return probe
}

// ompProbeSessions is openCodeProbeSessions for the indexed omp sessions.
func ompProbeSessions(sessions []store.OMPSession) []gather.OMPSession {
	probe := make([]gather.OMPSession, 0, len(sessions))
	for index := range sessions {
		probe = append(probe, gather.OMPSession{ID: sessions[index].ID, Path: sessions[index].Path})
	}
	return probe
}

// Gather probes every live tmux pane and engine process against the loaded
// data. Unless readOnly, it also applies the window renames the probe asks
// for; a rename failure is reported on stderr and never fails the pass. A
// readOnly pass plans no rename: PlanRenames does.
func Gather(
	ctx context.Context,
	database *store.Store,
	env Env,
	data Data,
	readOnly bool,
	warn Warn,
	stderr io.Writer,
) (gather.Snapshot, error) {
	return gatherLive(ctx, database, env, data, readOnly, !readOnly, warn, stderr)
}

// PlanRenames is a readOnly Gather whose snapshot also names the window
// renames a writing one would apply.
func PlanRenames(
	ctx context.Context, database *store.Store, env Env, data Data, warn Warn,
) (gather.Snapshot, error) {
	return gatherLive(ctx, database, env, data, true, true, warn, io.Discard)
}

func gatherLive(
	ctx context.Context,
	database *store.Store,
	env Env,
	data Data,
	readOnly, renames bool,
	warn Warn,
	stderr io.Writer,
) (gather.Snapshot, error) {
	// Built for the first Codex pane that needs a name: many a pass has none.
	codexNames := sync.OnceValues(func() (byPath, byID map[string]naming.CodexName) {
		return naming.CodexNameIndex(store.CodexThreads(data.Rollouts), data.CxNames)
	})
	tmuxClient := gather.TmuxProbe{TmuxDir: env.Paths.TmuxDir}
	// The pane-binding manager lets the rollout-less live-process resolver
	// (store.NewCodexThreadResolverRoots) rank a pane's fleet-recorded thread
	// binding over its own birth-window guess — the guess never moves once a
	// pane clears, since the pane's TUI process is not restarted.
	bindingManager, err := kill.New(database, KillDependencies(env.Runtime()))
	if err != nil {
		return gather.Snapshot{}, fmt.Errorf("prepare Codex pane binding resolver: %w", err)
	}
	gatherer, err := gather.New(gather.Dependencies{
		Paths: &env.Paths,
		Tmux:  tmuxClient,
		CodexName: func(rolloutPath string) naming.CodexName {
			byPath, _ := codexNames()
			return byPath[filepath.Clean(rolloutPath)]
		},
		CodexIDName: func(threadID string) naming.CodexName {
			_, byID := codexNames()
			return byID[threadID]
		},
		CodexThread: store.NewCodexThreadResolverRoots(
			ctx, env.Config.CodexHomes(), bindingManager.CodexPaneBound(ctx),
		),
		CodexHomes:       env.Config.CodexHomes(),
		ClaudeBinary:     env.Config.Claude.Binary,
		CodexBinary:      env.Config.Codex.Binary,
		OpenCodeBinary:   env.Config.OpenCode.Binary,
		OpenCodeSessions: openCodeProbeSessions(data.OpenCodeSessions),
		OMPBinary:        env.Config.OMP.Binary,
		OMPSessions:      ompProbeSessions(data.OMPSessions),
		LabelEmojis:      env.Config.LabelEmojis(),
		ReadOnly:         readOnly,
		NoRenames:        !renames,
	})
	if err != nil {
		return gather.Snapshot{}, err
	}
	live, err := gatherer.Gather(ctx)
	if err != nil {
		return gather.Snapshot{}, err
	}
	for _, warning := range live.Warnings {
		warn(warning)
	}
	if !readOnly {
		for _, rename := range live.Renames {
			if err := tmuxClient.RenameWindow(ctx, rename); err != nil {
				fmt.Fprintf(stderr, "pfm: %v\n", err)
				continue
			}
			for index := range live.Panes {
				if live.Panes[index].Socket == rename.Socket &&
					live.Panes[index].WindowID == rename.WindowID {
					live.Panes[index].WindowName = rename.TargetName
				}
			}
		}
	}
	return live, nil
}

// rowsForKill shares the no-index snapshot used for explicit and self targets.
func rowsForKill(
	ctx context.Context,
	database *store.Store,
	stderr io.Writer,
	runtime *pfmconfig.Runtime,
) ([]compose.Row, error) {
	request := Request{View: compose.AllView, Runtime: runtime}
	env, err := ResolveEnv(request)
	if err != nil {
		return nil, fmt.Errorf("resolve env: %w", err)
	}
	data, err := LoadData(ctx, database)
	if err != nil {
		return nil, fmt.Errorf("load data: %w", err)
	}
	live, err := Gather(ctx, database, env, data, false, PrintWarn(stderr), stderr)
	if err != nil {
		return nil, fmt.Errorf("gather: %w", err)
	}
	return ComposeFleet(env, request.View, data, live).Rows, nil
}
