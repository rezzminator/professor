package action

import (
	"context"
	"io"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/gather"
)

// Request is the selected row and what its open needs.
type Request struct {
	Row            compose.Row
	PrimaryAccount int
	Cache1H        bool
	Home           string
	Config         pfmconfig.Config
}

// ActionPane is the tmux state solo reads.
type ActionPane struct {
	PaneID         string
	TTY            string
	SessionName    string
	WindowName     string
	WindowIndex    int
	CurrentCommand string
}

// TmuxClient contains only action mutations and prerequisite probes.
type TmuxClient interface {
	ListPanes(ctx context.Context, socket string) ([]ActionPane, error)
	ServerState(ctx context.Context, socket string) (gather.ServerState, error)
	KillPane(ctx context.Context, socket, paneID string) error
	KillServer(ctx context.Context, socket string) error
}

// Process is a process a caller's argv match found.
type Process struct {
	PID  int
	Argv []string
}

// ProcessTable supplies process snapshots without exposing /proc to the action core.
type ProcessTable interface {
	Processes(ctx context.Context, argvMatches func(argv []string) bool) ([]Process, error)
}

// Dependencies replace every effect boundary in jailed tests.
type Dependencies struct {
	Tmux      TmuxClient
	Processes ProcessTable
	Stderr    io.Writer
}

// Executor performs preparations and returns the only line the caller may
// write to stdout.
type Executor struct {
	processes ProcessTable
	tmux      TmuxClient
	stderr    io.Writer
	sidDir    string
}
