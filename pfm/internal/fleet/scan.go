// Package fleet takes one snapshot of every chat on the machine: an index
// delta over transcripts and rollouts, a live gather of tmux panes and engine
// processes, the Codex pane reconcile, and the composed rows. The picker,
// `pfm chat ls`, MCP ls and every verb that resolves a chat by name read
// the fleet through Scan, so a chat one surface can see is a chat all of them
// can address.
package fleet

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"sync"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	fleetindex "github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// TestNowNSEnv pins the scan clock under test — a jail's fixtures carry fixed
// timestamps, and a real clock would age them out of every recency cap.
const TestNowNSEnv = "PFM_TEST_NOW_NS"

// Request is one scan's scope.
type Request struct {
	Workbenches bool
	View        compose.View
	// ReadOnly scans write nothing: no tmux window renames and no Codex pane
	// reconcile. Every verb that only resolves a target scans read-only.
	ReadOnly bool
	// Runtime is the process's loaded machine policy. Nil resolves paths and
	// runs on the default config.
	Runtime *pfmconfig.Runtime
	// NoCurrentDir composes as if from no directory: the working directory
	// neither seeds its project's root nor leads the order, so every row files
	// under the same place wherever the scanning command runs.
	NoCurrentDir bool
}

// Env is the machine state one scan composes against.
type Env struct {
	Workbenches     []workbench.Bench
	WorkbenchErrors []workbench.WalkError
	Paths           paths.Values
	Config          pfmconfig.Config
	CurrentDir      string
	NowNS           int64
	// Primary is the operator's primary Claude account (see PrimaryAccount).
	Primary int
	// Faults are environment reads that fell back to a default; every scan
	// reports them among its Errors.
	Faults []string
}

// Runtime is the Env's machine policy in the shape every fleet writer takes.
func (env Env) Runtime() pfmconfig.Runtime {
	return pfmconfig.Runtime{Config: env.Config, Paths: env.Paths}
}

// Result is one composed snapshot of the fleet.
type Result struct {
	Errors   []string
	Output   compose.Output
	Live     gather.Snapshot
	Counters fleetindex.Counters
	Env      Env
	// Data is what the scan composed its rows from (Scan only; ScanCached leaves it empty).
	Data Data
}

// Scan runs the index delta, gathers live state, reconciles Codex panes (not
// in a ReadOnly scan), and composes the rows. Gather warnings print to stderr.
func Scan(
	ctx context.Context,
	database *store.Store,
	request Request,
	stderr io.Writer,
) (result Result, err error) {
	end := obs.Transition(ctx, "fleet", "stale", "scanned", "roster gathered")
	defer func() { end(err) }()
	env, err := ResolveEnv(request)
	if err != nil {
		return Result{}, err
	}
	seats := startNativeSeats(ctx, env, request)
	defer seats()
	indexer, err := fleetindex.NewWithRoots(database, env.Paths, env.Paths.Roots)
	if err != nil {
		return Result{}, err
	}
	// The machine is probed while the index is brought up to date; the probe
	// waits for the rows only to name what it found.
	indexed := startIndexed(ctx, indexer, database, env)
	live, gatherErr := gatherBeside(ctx, database, env, func() Data { return indexed().data },
		request.ReadOnly, PrintWarn(stderr), stderr)
	read := indexed()
	if read.partial != nil {
		// Failed engines keep their prior rows: list from the index and say so.
		fmt.Fprintf(stderr, "pfm: index warning: %v\n", read.partial)
	}
	if err := cmp.Or(read.err, gatherErr); err != nil {
		return Result{}, err
	}
	data := read.data
	// The one-shot path reconciles too: a /clear observed here must not wait
	// for somebody to open the picker before the fleet stops pointing at the
	// thread it replaced. A read-only scan still writes nothing.
	if !request.ReadOnly && ReconcileCodexPanes(ctx, database, live, env.Runtime(), PrintWarn(stderr)) {
		data, err = LoadData(ctx, database)
		if err != nil {
			return Result{}, err
		}
		// A pass that moved a binding changed what the resolver answers for
		// the pane's own process: `live` above was gathered BEFORE the move,
		// so its LiveCodex.RolloutPath still names the thread the pane just
		// left. Composing from that snapshot renders the successor `↻`
		// (resumable) for this whole call instead of `●` (live) — gather
		// again against the reconciled data before this call hands anybody
		// a row.
		live, err = Gather(ctx, database, env, data, request.ReadOnly, PrintWarn(stderr), stderr)
		if err != nil {
			return Result{}, err
		}
		seats()
		seats = startNativeSeats(ctx, env, request)
	}
	output, failures := composeNativeFleet(ctx, database, env, request, data, live, seats())
	failures = append(slices.Clone(env.Faults), failures...)
	return Result{
		Errors:   failures,
		Output:   output,
		Live:     live,
		Counters: read.counters,
		Env:      env,
		Data:     data,
	}, nil
}

// indexedRead is the index brought up to date and the rows it then holds.
type indexedRead struct {
	counters fleetindex.Counters
	partial  *fleetindex.PartialError
	data     Data
	err      error
}

// startIndexed runs the index delta and reads its rows, and returns the wait
// for them.
func startIndexed(
	ctx context.Context, indexer *fleetindex.Indexer, database *store.Store, env Env,
) func() indexedRead {
	done := make(chan indexedRead, 1)
	go func() {
		var read indexedRead
		read.counters, read.err = indexer.Run(ctx, fleetindex.Options{PriorityCWD: env.CurrentDir})
		if errors.As(read.err, &read.partial) {
			read.err = nil
		}
		if read.err == nil {
			read.data, read.err = LoadData(ctx, database)
		}
		done <- read
	}()
	return sync.OnceValue(func() indexedRead { return <-done })
}

// ScanCached composes from the index as it stands — no index delta, no live
// gather — for a picker's first frame while the real scan runs.
func ScanCached(
	ctx context.Context,
	database *store.Store,
	request Request,
) (Result, error) {
	env, err := ResolveEnv(request)
	if err != nil {
		return Result{}, err
	}
	seats := startNativeSeats(ctx, env, request)
	defer seats()
	var data Data
	if request.View == compose.DefaultView {
		data, err = LoadDefaultData(ctx, database)
	} else {
		data, err = LoadData(ctx, database)
	}
	if err != nil {
		return Result{}, err
	}
	output, failures := composeNativeFleet(
		ctx,
		database,
		env,
		request,
		data,
		gather.Snapshot{},
		seats(),
	)
	failures = append(slices.Clone(env.Faults), failures...)
	return Result{
		Output: output,
		Errors: failures,
		Env:    env,
	}, nil
}

// RowAddress is the engine, transcript, and live tmux address carried by one
// composed fleet row.
type RowAddress struct {
	Engine      pfmengine.ID
	RolloutPath string
	Socket      string
	PaneID      string
}

// ResolveRow looks id up in a compose pass over CURRENT database state
// plus a live gather — the picker's own source of truth for what exists right
// now — and reports the engine, rollout path, and live tmux address (socket
// name, pane id) of the row that carries it. It finds exactly the ids the
// picker displays, including a live agent row and a live Codex pane the
// index has not caught up with; an id nothing composes returns found=false,
// which leaves an ordinary kill free to refuse it as unindexed. A failed pass
// returns an error instead of reading as that genuine absence. A row with no
// live socket returns an empty socket and pane, which is how kill.Manager tells
// a hide of a resumable-only chat from a hide of a live one — the latter also
// ends it.
//
// The rollout path lets kill.Manager resolve an UNINDEXED Codex lineage
// member to its root through the file's own session_meta header
// (resolveUnindexedCodexParent) instead of hiding under the member's own id
// — the id compose never carries once a full lineage IS indexed, since a
// Codex row is always keyed on its lineage root, never a member.
//
// This deliberately skips the indexer Scan runs: a caller resolving one
// id for a kill has no business reconciling the whole filesystem index, and
// a delta run can prune a transcript row whose file is not there YET — the
// exact row a kill right after spawning a chat is racing to catch.
func ResolveRow(
	ctx context.Context,
	database *store.Store,
	id string,
	stderr io.Writer,
	runtime *pfmconfig.Runtime,
) (RowAddress, bool, error) {
	rows, err := rowsForKill(ctx, database, stderr, runtime)
	if err != nil {
		return RowAddress{}, false, fmt.Errorf("resolve row %q: %w", id, err)
	}
	for index := range rows {
		row := rows[index]
		if row.ID == id {
			return RowAddress{
				Engine:      compose.EngineForKind(row.Kind),
				RolloutPath: row.Path,
				Socket:      row.Socket,
				PaneID:      row.PaneID,
			}, true, nil
		}
	}
	return RowAddress{}, false, nil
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

// ResolveEnv reads the machine state a scan composes against: the request's
// runtime (or resolved defaults), the working directory, the clock
// (TestNowNSEnv under test), and the primary account.
func ResolveEnv(request Request) (Env, error) {
	var resolved paths.Values
	var machine pfmconfig.Config
	if request.Runtime != nil {
		resolved = request.Runtime.Paths
		machine = request.Runtime.Config
	} else {
		var err error
		resolved, err = pfmconfig.ResolvePaths()
		if err != nil {
			return Env{}, err
		}
		machine = pfmconfig.Defaults(
			resolved.Home,
			resolved.Roots[pfmengine.Claude],
			resolved.FirstRoot(pfmengine.Codex),
		)
	}
	currentDir := ""
	if !request.NoCurrentDir {
		var err error
		currentDir, err = os.Getwd()
		switch {
		case errors.Is(err, fs.ErrNotExist):
			// A removed directory (a worktree gone under a long-lived MCP server
			// or painter) holds no project to lead: compose from no directory.
			obs.Logger(context.Background()).Warn("fleet scan: working directory removed; composing from none",
				"error", err)
			currentDir = ""
		case err != nil:
			return Env{}, fmt.Errorf("read current directory: %w", err)
		}
	}
	nowNS := clock.Real.Now().UnixNano()
	if value := (paths.OSEnv{}).Get(TestNowNSEnv); value != "" {
		parsed, parseErr := strconv.ParseInt(value, 10, 64)
		if parseErr != nil {
			return Env{}, fmt.Errorf("%s: %w", TestNowNSEnv, parseErr)
		}
		nowNS = parsed
	}
	env := Env{
		Paths:      resolved,
		CurrentDir: currentDir,
		NowNS:      nowNS,
		Config:     machine,
	}
	primary, err := PrimaryAccountOrImplicit(resolved, machine)
	if err != nil {
		// An unreadable store must not blank the fleet: compose on the
		// implicit account, as the launchers do, and say so.
		fault := fmt.Sprintf("primary account unreadable (%v); composing on account %d", err, primary)
		obs.Logger(context.Background()).Warn("fleet.primary.unreadable", obs.FieldErr, fault)
		env.Faults = append(env.Faults, fault)
	}
	env.Primary = primary
	if request.Workbenches {
		benches, faults, err := workbench.ReadCache(paths.WorkbenchCache(resolved))
		if err == nil {
			env.Workbenches, env.WorkbenchErrors = benches, faults
		} else {
			// An unreadable cache must not hide the benches: discover them live
			// under the cwd's managed root and keep the cache failure among the rows.
			faults := []workbench.WalkError{
				{Root: currentDir, Path: paths.WorkbenchCache(resolved), Err: err},
			}
			roots, rootsErr := workbench.ManagedRoots([]string{currentDir})
			if rootsErr != nil {
				faults = append(faults, workbench.WalkError{Root: currentDir, Path: currentDir, Err: rootsErr})
			}
			var walkErrors []workbench.WalkError
			env.Workbenches, walkErrors = workbench.Discover(context.Background(), roots)
			faults = append(faults, walkErrors...)
			env.WorkbenchErrors = faults
		}
	}
	return env, nil
}

// ComposeFleet classifies, merges and sorts one view's rows from the loaded
// data and the live snapshot. It never writes. Default data whose live rows
// claim a chat composes through ComposeNative, which recounts around them.
func ComposeFleet(
	env Env,
	view compose.View,
	data Data,
	live gather.Snapshot,
	native ...gather.HerdrSeat,
) compose.Output {
	data, live, native = followContinuations(data, live, native)
	launches, launchErr := fleetdb.OpenLaunches(context.Background(), env.Paths)
	if launches != nil {
		defer func() { _ = launches.Close() }()
	}
	return compose.Compose(compose.Input{
		Workbenches:      env.Workbenches,
		WorkbenchErrors:  env.WorkbenchErrors,
		Snapshot:         live,
		HerdrSeats:       native,
		Transcripts:      data.Transcripts,
		Rollouts:         data.Rollouts,
		CodexLineages:    data.CodexLineages,
		OpenCodeSessions: data.OpenCodeSessions,
		CxNames:          data.CxNames,
		Killed:           data.Killed,
		CachedCounts:     data.CachedCounts,
		Spaces:           data.Spaces,
		ClaudeSeats:      claudeSeats(env.Config.Accounts),
		CodexHomes:       codexAccountRoots(env.Config.CodexAccounts),
		Launches:         launches,
		LaunchError:      launchErr,
		Options: compose.Options{
			View:                view,
			CurrentDir:          env.CurrentDir,
			CurrentSocket:       CurrentSocket(),
			PrimaryAccount:      env.Primary,
			CodexAccountIDs:     env.Config.CodexAccountIDs(),
			PrimaryCodexAccount: env.Config.PrimaryCodexAccount(),
			OpenCodeAccountIDs:  env.Config.OpenCodeAccountIDs(),
			PrimaryOpenCode:     env.Config.PrimaryOpenCodeAccount(),
			NowNS:               env.NowNS,
		},
	})
}
