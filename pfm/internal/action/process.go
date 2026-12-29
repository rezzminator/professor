package action

import (
	"context"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/gather"
)

// RealProcesses reads the processes a caller matches by argv through
// gather's table: Root "" is the kernel's own, an existing directory a jail.
type RealProcesses struct {
	Root string
}

func (processes RealProcesses) Processes(
	ctx context.Context, matches func(argv []string) bool,
) ([]Process, error) {
	// A jail root that does not exist is an error, never the live table.
	table, err := gather.OpenProcFS(processes.Root)
	if err != nil {
		return nil, fmt.Errorf("read process table: %w", err)
	}
	pids, err := table.PIDs()
	if err != nil {
		return nil, err
	}
	result := make([]Process, 0)
	for _, pid := range pids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// A process whose argv is withheld or that ended is no candidate.
		if argv, err := table.Cmdline(pid); err == nil && len(argv) != 0 && matches(argv) {
			result = append(result, Process{PID: pid, Argv: argv})
		}
	}
	return result, nil
}
