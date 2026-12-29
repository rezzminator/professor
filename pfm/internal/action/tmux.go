package action

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/gather"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// TmuxExecutor invokes tmux only through the configured jailed socket directory.
type TmuxExecutor struct {
	Binary  string
	TmuxDir string
}

// ListPanes is the one bounded pane read (gather.ProbePanes): a dead server is
// an error, and a hung one ErrServerUnresponsive, never an empty list.
func (tmux TmuxExecutor) ListPanes(
	ctx context.Context,
	socket string,
) ([]ActionPane, error) {
	listed, err := gather.ProbePanes(ctx, tmux.Binary, filepath.Join(tmux.TmuxDir, socket))
	if err != nil {
		return nil, err
	}
	panes := make([]ActionPane, 0, len(listed))
	for index := range listed {
		pane := &listed[index]
		panes = append(panes, ActionPane{
			PaneID:         pane.PaneID,
			TTY:            strings.TrimPrefix(pane.TTY, "/dev/"),
			SessionName:    pane.SessionName,
			WindowName:     pane.WindowName,
			WindowIndex:    pane.WindowIndex,
			CurrentCommand: pane.CurrentCommand,
		})
	}
	return panes, nil
}

// ServerState asks the one tmux-server probe (gather.ProbeServer) about socket.
func (tmux TmuxExecutor) ServerState(ctx context.Context, socket string) (gather.ServerState, error) {
	state, _, err := gather.ProbeServer(ctx, tmux.Binary, filepath.Join(tmux.TmuxDir, socket))
	return state, err
}

func (tmux TmuxExecutor) KillPane(
	ctx context.Context,
	socket, paneID string,
) error {
	return tmux.socket().KillPane(ctx, socket, paneID)
}

func (tmux TmuxExecutor) KillServer(
	ctx context.Context,
	socket string,
) error {
	return tmux.socket().KillServer(ctx, socket)
}

// socket is the one tmux-addressing wrapper (internal/tmux.Socket).
func (tmux TmuxExecutor) socket() pfmtmux.Socket {
	return pfmtmux.Socket{Binary: tmux.Binary, Dir: tmux.TmuxDir}
}
