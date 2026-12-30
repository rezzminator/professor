// Package gather probes live tmux and process state without indexing files.
// The screen of a Codex chat that runs on an app server of its own is paired with it in codexscreen.go.
// The durable Herdr seats are listed, and their proofs run, in herdrlisting.go.
// A native Herdr seat's pane is the one holding its saved terminal (herdrpanes.go).
// A seat is judged dead, its supervisor exited or its Herdr socket file gone, in herdrgone.go.
// A seat whose pane a restarted Herdr server restored, its restored launch not started yet, is judged in herdrrestore.go.
// The Gatherer, its Dependencies and New, which builds it from the caller's paths, live in gatherer.go.
// A recorded native seat is read, and its supervisor's birth stamped on it, in herdrseat.go.
// What Claude records of a process of its own, a background agent among them, is read in agents_bgjob.go.
// What an OpenCode terminal title says of its chat is read in opencodetitle.go.
// A live omp chat is found on its pane in ompproc.go, and the session it shows named in ompsession.go.
// An omp chat's Herdr seat follows it to the session it moved to in ompseat.go.
// The session Herdr says a pane runs is read, an omp's as the chat its file holds, in herdrclaim.go.
// A polling loop's hint that a process ended is GoneWake, in gonewake.go.
// Many options of a tmux server are read at once in tmuxoptions.go.
// A Claude server's panes and its chat's screen are read in one tmux process in panescreens.go.
// A Linux-shaped proc table reads each /proc/<pid> file in procfs_read.go, a process exiting mid-read reading as gone.
// The folder a process works in, and whether it is deleted, is read in workingdir.go.
// What a /proc/<pid>/status file says of who a process is is parsed in procstatus.go.
// Linux control groups, who runs in them, a process's memory and its standing when the kernel must kill one are in
// cgroup.go, a group's memory and its limits in cgroup_memory.go.
// The processes begun since a look before are told, without listing all, in births.go, each kernel's way in
// births_linux.go and births_darwin.go.
package gather

import (
	"context"
	"maps"
	"slices"
	"sort"

	"golang.org/x/sync/errgroup"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/naming"
)

// Gather probes live state. Pane-dependent filesystem and ProcFS probes run
// concurrently after the one-command-per-socket tmux snapshot is available.
func (gatherer *Gatherer) Gather(ctx context.Context) (Snapshot, error) {
	var tmuxProbe TmuxSnapshot
	var err error
	tmux := gatherer.tmux
	if probe, plain := tmux.(TmuxProbe); plain && !gatherer.noRenames {
		tmux = newPaneScreens(probe)
	}
	if gatherer.readOnly {
		tmuxProbe, err = ProbeTmuxReadOnly(
			ctx,
			gatherer.paths.TmuxDir,
			tmux,
			gatherer.now(),
		)
	} else {
		tmuxProbe, err = ProbeTmux(
			ctx,
			gatherer.paths.TmuxDir,
			tmux,
			gatherer.now(),
		)
	}
	if err != nil {
		return Snapshot{}, err
	}

	// Fetched once and shared: the Codex, agent and Claude detectors used to
	// enumerate every /proc pid separately. One walk feeds them, OpenCode's and omp's.
	cmdlines, err := processCmdlines(gatherer.proc)
	if err != nil {
		return Snapshot{}, err
	}

	var crumbs CrumbProbe
	var codex []LiveCodex
	var openCode []LiveOpenCode
	var omp []LiveOMP
	var ompWarnings []string
	var claudeProcesses []ClaudeProcess
	var agents []Agent
	var agentWarnings []string
	var paneLabels []PaneLabel
	group, _ := errgroup.WithContext(ctx)
	group.Go(func() error {
		capturer, ok := tmux.(PaneCapturer)
		if !ok || gatherer.noRenames {
			return nil
		}
		paneLabels = CaptureClaudeLabels(ctx, capturer, tmuxProbe.Panes, gatherer.labelEmojis)
		return nil
	})
	group.Go(func() error {
		var err error
		crumbs, err = scanCrumbs(gatherer.paths.SIDDir, tmuxProbe.Panes, !gatherer.readOnly, tmuxProbe.Unreadable)
		return err
	})
	group.Go(func() error {
		var err error
		codex, err = detectCodexThreadsInRootsFrom(
			cmdlines,
			gatherer.proc,
			gatherer.codexHomes,
			tmuxProbe.Panes,
			gatherer.codexThread,
			gatherer.codexBinary,
		)
		return err
	})
	group.Go(func() error {
		var err error
		openCode, err = detectOpenCodeFrom(
			cmdlines,
			gatherer.proc,
			tmuxProbe.Panes,
			gatherer.openCodeSessions,
			gatherer.openCodeBinary,
		)
		return err
	})
	group.Go(func() error {
		omp, ompWarnings = detectOMPFrom(
			cmdlines,
			gatherer.proc,
			gatherer.paths.Roots[pfmengine.OMP],
			tmuxProbe.Panes,
			gatherer.ompSessions,
			gatherer.ompBinary,
		)
		return nil
	})
	group.Go(func() error {
		var err error
		agents, agentWarnings, err = detectAgentsFrom(
			cmdlines,
			gatherer.proc,
			gatherer.paths.Home,
			tmuxProbe.Panes,
			gatherer.claudeBinary,
		)
		return err
	})
	group.Go(func() error {
		var err error
		claudeProcesses, err = detectClaudeProcessesFrom(
			cmdlines,
			gatherer.proc,
			tmuxProbe.Panes,
			gatherer.claudeBinary,
		)
		return err
	})
	if err := group.Wait(); err != nil {
		return Snapshot{}, err
	}

	crumblessLive := DetectCrumblessLive(
		gatherer.proc,
		claudeProcesses,
		crumbs.Crumbs,
		tmuxProbe.Panes,
	)

	var renames []WindowRename
	if !gatherer.noRenames {
		renames = computeWindowRenames(
			tmuxProbe.Panes,
			codex,
			paneLabels,
			gatherer.codexName,
			gatherer.codexIDName,
		)
	}

	return Snapshot{
		Panes:             append([]ProbePane(nil), tmuxProbe.Panes...),
		Crumbs:            append([]Crumb(nil), crumbs.Crumbs...),
		Codex:             append([]LiveCodex(nil), codex...),
		OpenCode:          append([]LiveOpenCode(nil), openCode...),
		OMP:               omp,
		ClaudeProcesses:   append([]ClaudeProcess(nil), claudeProcesses...),
		Agents:            append([]Agent(nil), agents...),
		Renames:           renames,
		CrumblessLive:     append([]CrumblessLive(nil), crumblessLive...),
		CorpseSwept:       append([]string(nil), tmuxProbe.CorpseSwept...),
		StaleSwept:        append([]string(nil), crumbs.StaleSwept...),
		Warnings:          slices.Concat(tmuxProbe.ProbeWarnings, agentWarnings, crumbs.Warnings, ompWarnings),
		UnreadableSockets: maps.Clone(tmuxProbe.Unreadable),
	}, nil
}

// computeWindowRenames converges BOTH engines' window names — the fleet's DNS
// records — in one pass. A codex window follows the thread's indexed name; a
// claude window follows the 🔖 label its own statusline renders, which is what
// /rename set and what chat.sh resolves a chat by. Two writers of one name is
// how a chat ends up answering to something nobody typed, so this is the only
// one.
func computeWindowRenames(
	panes []ProbePane, codex []LiveCodex,
	labels []PaneLabel,
	resolveRollout CodexNameResolver,
	resolveID CodexIDNameResolver,
) []WindowRename {
	if resolveRollout == nil && resolveID == nil && len(labels) == 0 {
		return nil
	}
	paneByTarget := make(map[string]ProbePane, len(panes))
	for index := range panes {
		pane := panes[index]
		paneByTarget[pane.Socket+"\x00"+pane.PaneID] = pane
	}
	seenWindows := make(map[string]struct{})
	planned := make([]WindowRename, 0)
	for _, live := range codex {
		pane, found := paneByTarget[live.Socket+"\x00"+live.PaneID]
		if !found {
			continue
		}
		chatName := codexWindowName(live, resolveRollout, resolveID)
		target := WindowNameFor(chatName.Name)
		if target == "" || pane.WindowName == target || pane.WindowID == "" {
			continue
		}
		key := pane.Socket + "\x00" + pane.WindowID
		if _, duplicate := seenWindows[key]; duplicate {
			continue
		}
		seenWindows[key] = struct{}{}
		planned = append(planned, WindowRename{
			Socket:      pane.Socket,
			SessionName: pane.SessionName,
			WindowID:    pane.WindowID,
			CurrentName: pane.WindowName,
			TargetName:  target,
			ChatName:    chatName.Name,
			Automatic:   !chatName.User,
		})
	}
	planned = append(
		planned,
		claudeWindowRenames(paneByTarget, labels, seenWindows)...,
	)

	// Two windows converging on ONE name is an ambiguity, not a rename: the
	// window name is how the fleet addresses a chat, so two chats answering to
	// it is worse than either keeping the name it has. Skip both windows.
	windowsByTarget := make(map[string]int, len(planned))
	for _, rename := range planned {
		windowsByTarget[rename.TargetName]++
	}
	renames := make([]WindowRename, 0, len(planned))
	for _, rename := range planned {
		if windowsByTarget[rename.TargetName] > 1 {
			continue
		}
		renames = append(renames, rename)
	}
	sort.Slice(renames, func(left, right int) bool {
		if renames[left].Socket != renames[right].Socket {
			return renames[left].Socket < renames[right].Socket
		}
		return renames[left].WindowID < renames[right].WindowID
	})
	return renames
}

// claudeWindowRenames plans the claude half: one window takes the 🔖 label its
// own panes render.
//
// A window is left ALONE — never renamed — when its panes disagree about the
// label (two /chat:branch siblings share a window and a window name cannot
// carry both) or when any of its panes could not be captured at all. A failed
// capture is not an absent label: renaming from the sibling that DID answer
// would stamp one chat's name on a window hosting two.
func claudeWindowRenames(
	paneByTarget map[string]ProbePane, labels []PaneLabel,
	seenWindows map[string]struct{},
) []WindowRename {
	type windowPlan struct {
		pane  ProbePane
		label string
		skip  bool
	}
	order := make([]string, 0, len(labels))
	plans := make(map[string]*windowPlan, len(labels))
	for _, label := range labels {
		key := label.Socket + "\x00" + label.WindowID
		plan, found := plans[key]
		if !found {
			plan = &windowPlan{}
			plans[key] = plan
			order = append(order, key)
		}
		if label.Failed || naming.ReservedLabel(label.Label) {
			plan.skip = true
			continue
		}
		if label.Label == "" {
			continue
		}
		clipped := WindowNameFor(label.Label)
		if plan.label != "" && plan.label != clipped {
			plan.skip = true
			continue
		}
		pane, found := paneByTarget[label.Socket+"\x00"+label.PaneID]
		if !found {
			continue
		}
		plan.label = clipped
		plan.pane = pane
	}

	renames := make([]WindowRename, 0, len(order))
	for _, key := range order {
		plan := plans[key]
		if plan.skip || plan.label == "" || plan.pane.WindowID == "" {
			continue
		}
		if plan.pane.WindowName == plan.label {
			continue
		}
		if _, duplicate := seenWindows[key]; duplicate {
			continue
		}
		seenWindows[key] = struct{}{}
		renames = append(renames, WindowRename{
			Socket:      plan.pane.Socket,
			SessionName: plan.pane.SessionName,
			WindowID:    plan.pane.WindowID,
			CurrentName: plan.pane.WindowName,
			TargetName:  plan.label,
		})
	}
	return renames
}

// codexWindowName walks the naming rungs for one live Codex pane: the rollout
// file it holds, then the thread id it was identified by. A resumed or
// paginated session has only the second — keying the rename on the rollout
// path alone left every such window carrying the name it was born with, or,
// worse, a sibling's.
func codexWindowName(
	live LiveCodex,
	resolveRollout CodexNameResolver,
	resolveID CodexIDNameResolver,
) naming.CodexName {
	if resolveRollout != nil && live.RolloutPath != "" {
		if name := resolveRollout(live.RolloutPath); name.Name != "" {
			return name
		}
	}
	if resolveID != nil && live.ThreadID != "" {
		return resolveID(live.ThreadID)
	}
	return naming.CodexName{}
}

// WindowNameRunes bounds a tmux window name. A tab is a handful of columns
// wide, and a name that overflows it is a name nobody can read anyway.
const WindowNameRunes = 24

// WindowNameFor is the ONE mapping from a chat's name — a codex thread name or
// a claude 🔖 label — to the tmux window name it converges on.
//
// Every writer of a window name calls it: both halves of computeWindowRenames
// here, and the claude statusline's own convergence (a /rename must not wait
// for the name-sync timer). Two writers that clipped differently would each
// see the other's name as drift and rename the window back and forth forever.
func WindowNameFor(name string) string {
	if naming.ReservedLabel(name) {
		return ""
	}
	return naming.ClipRunes(name, WindowNameRunes)
}
