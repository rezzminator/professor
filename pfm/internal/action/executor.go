package action

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// New constructs an action executor using only K4-overridable paths.
func New(dependencies Dependencies) (*Executor, error) {
	resolved, err := paths.Resolve()
	if err != nil {
		return nil, fmt.Errorf("resolve action paths: %w", err)
	}
	tmux := dependencies.Tmux
	if tmux == nil {
		tmux = TmuxExecutor{TmuxDir: resolved.TmuxDir}
	}
	processes := dependencies.Processes
	if processes == nil {
		processes = RealProcesses{Root: resolved.ProcRoot}
	}
	stderr := dependencies.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	return &Executor{
		tmux: tmux, processes: processes, stderr: stderr, sidDir: resolved.SIDDir,
	}, nil
}

// Open opens a row that is no terminal of crosschat's and returns the sole eval line: a booting seat is attached, a
// Claude daemon agent goes to the agent router once every other pane holding it is closed.
func (executor *Executor) Open(ctx context.Context, request Request) (line string, err error) {
	trail := obs.NewTrail(ctx, "action", "requested")
	defer func() { trail.End(err) }()
	if executor == nil {
		return "", errors.New("action executor is nil")
	}
	switch request.Row.Kind {
	case compose.Booting:
		// Its socket is the only identity it has; no transcript exists yet to resume.
		if request.Row.Socket == "" {
			return "", errors.New("live action requires a socket")
		}
		if hasNUL(request.Row.Socket, request.Row.SessionName) {
			return "", errActionNUL
		}
		target := request.Row.SessionName
		if target == "" {
			target = request.Row.Socket
		}
		trail.Reach("opened", "pane attached")
		return AttachLine(request.Row.Socket, target), nil
	case compose.Agent:
	default:
		return "", fmt.Errorf("row kind %s is not opened here", request.Row.Kind)
	}
	if line, err = planAgent(request); err != nil {
		return "", err
	}
	if err := executor.Solo(ctx, request.Row.ID); err != nil {
		return "", err
	}
	trail.Reach("opened", "agent router")
	return line, nil
}
