// Package paint paints Herdr's chat-aware status indicators on the tabs and
// files chats under Herdr's places. What it cannot read itself, the chat
// statuses and the fleet's rows, its caller passes in (Host). Files:
//   - paint.go: the painter's entry point (Indicators) and what it takes from its caller;
//   - indicators.go, probe.go and config.go paint the tab indicators;
//     claim.go reads the session Herdr says a pane runs, and views the tab of a hand-started omp chat by it;
//     probe_inputs.go renders and diffs the probe's input lines;
//     probe_titles.go reads the titles a tabbed chat's transcript or OpenCode store names;
//     opencode.go names the tab of an OpenCode window by the session its terminal title shows;
//     run.go builds one painter run over a store it holds open across its ticks;
//     warnings.go picks the writer naming each tab diagnostic (tabDiagnostic).
//   - places.go lists the Herdr places.
package paint

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// FleetScan is one read-only scan of the fleet as the painter reads it: its
// rows, and each chat socket whose tmux server could not be read, with why.
type FleetScan struct {
	Rows       []compose.Row
	Unreadable map[string]string
}

// Inspector reads one chat's status for a run; Sweep lets go of what the
// last scan no longer inspected.
type Inspector interface {
	Inspect(ctx context.Context, target headless.Chat, now time.Time) (headless.Status, error)
	Rest(ctx context.Context, target headless.Chat, now time.Time) (headless.Status, error)
	Sweep()
}

// Host is what the painter takes from its caller: how chats are listed,
// inspected and read from their screens.
type Host struct {
	Inspector func(runtime *pfmconfig.Runtime) Inspector
	// Screen builds the reader of a chat's visible screen.
	Screen func(runtime *pfmconfig.Runtime) (func(context.Context, headless.Chat) (string, error), error)
	// Scan reads the fleet's rows from database, without the OpenCode windows
	// no seat owns: openCodeWindows paints those from its own read.
	Scan func(
		ctx context.Context, database *store.Store, warn io.Writer, runtime *pfmconfig.Runtime,
	) (FleetScan, error)
}

// Indicators is the actual plugin command's chat-aware painter.
// The inspector persists across half-second polls and incrementally reads tails.
func Indicators(ctx context.Context, socket, lockDir string, stderr io.Writer, host Host) (returnErr error) {
	persisted := tabIndicatorWarnings{dir: lockDir, stderr: stderr}
	runtime, err := pfmconfig.RuntimeOrDefault(nil)
	if err != nil {
		loadErr := fmt.Errorf("load tab indicator runtime: %w", err)
		_, writeErr := fmt.Fprintln(persisted, loadErr)
		return errors.Join(loadErr, writeErr)
	}
	lifecycle := tabIndicatorWarnings{dir: lockDir, stderr: stderr, info: true}
	run, err := newHerdrIndicatorRun(&runtime, persisted, lifecycle, host)
	if err != nil {
		_, writeErr := fmt.Fprintln(persisted, err)
		return errors.Join(err, writeErr)
	}
	defer func() {
		if err := run.held.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close the tab indicators' fleet store: %w", err))
		}
	}()
	// The painter persists its own diagnostics in the indicators log; only
	// stderr is shared, so one event is one row.
	return herdr.PaintIndicatorsWithTabs(
		ctx,
		socket,
		lockDir,
		stderr,
		run.provider.tabs,
		run.provider.changed,
		run.provePane,
	)
}
