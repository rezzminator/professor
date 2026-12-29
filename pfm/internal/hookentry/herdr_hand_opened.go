package hookentry

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/herdr"
)

// errOutsideSeat is a hook that inherited a native seat's pane and does not run
// under the seat's supervisor.
var errOutsideSeat = errors.New("native reporter is outside its saved supervisor ancestry")

// reportHandOpened reports the state of an engine its user typed into a Herdr
// pane, which no seat records. Only the pane's own foreground engine speaks for
// it: one a tool, or another chat, runs with that pane's environment is silent.
func (reporter *herdrReporter) reportHandOpened(ctx context.Context, proc gather.ProcFS, payload herdrPayload) error {
	action := reporter.plan(payload)
	if action == nil {
		return nil
	}
	target := reporter.processTarget()
	processes, err := herdr.ReadPaneProcesses(ctx, target.socket, target.pane)
	if err != nil {
		return fmt.Errorf("read the foreground of pane %s: %w", target.pane, err)
	}
	present, err := herdr.EngineForeground(processes, target.pane, reporter.options.engine)
	if err != nil || !present {
		return err
	}
	chain, err := herdrAncestry(proc, reporter.deps.getpid())
	if err != nil {
		return fmt.Errorf("hand-opened reporter %w", err)
	}
	// The nearest engine above the hook is the one that ran it: an engine that
	// started that one is another chat, and its pane is not this hook's to report.
	for _, pid := range chain {
		argv, err := proc.Cmdline(pid)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("hand-opened reporter ancestor %d: %w", pid, err)
		}
		if !pfmengine.MatchCommand(reporter.options.engine, argv, false) {
			continue
		}
		if !slices.ContainsFunc(processes.Foreground, func(process herdr.Process) bool { return process.PID == pid }) {
			return nil
		}
		reporter.handOpened = true
		return reporter.send(ctx, target, action, reporter.seq)
	}
	return nil
}
