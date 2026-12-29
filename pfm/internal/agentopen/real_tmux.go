package agentopen

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// RealTmux finds and attaches the tmux chat an agent already runs in.
type RealTmux struct {
	Binary string
	Dir    string
	Stderr io.Writer
}

func (tmux RealTmux) command(ctx context.Context, socket string, args ...string) *pfmtmux.Cmd {
	return pfmtmux.Exec(ctx, tmux.Binary, filepath.Join(tmux.Dir, socket), args...)
}

// SocketForPID finds the Claude socket whose pane runs pid, each server read
// through the one bounded pane read (gather.ProbeServer). A server that did
// not answer is never "not here": unless pid is found elsewhere, it is an error.
func (tmux RealTmux) SocketForPID(ctx context.Context, pid int) (string, error) {
	entries, err := os.ReadDir(tmux.Dir)
	if err != nil {
		return "", err
	}
	var unread []error
	for _, entry := range entries {
		if id, ok := pfmengine.FromSocket(entry.Name()); !ok || id != pfmengine.Claude {
			continue
		}
		state, panes, err := gather.ProbeServer(ctx, tmux.Binary, filepath.Join(tmux.Dir, entry.Name()))
		switch state {
		case gather.ServerDead:
			continue
		case gather.ServerAlive:
			for index := range panes {
				pane := &panes[index]
				if pane.PID == pid {
					return entry.Name(), nil
				}
			}
			continue
		}
		unread = append(unread, fmt.Errorf("list panes on %s: %w", entry.Name(), err))
	}
	return "", errors.Join(unread...)
}

func (tmux RealTmux) Attach(ctx context.Context, socket string) error {
	if err := spawn.RefuseTmuxClient("agent open", resolve.CallerEnvironment()); err != nil {
		return err
	}
	if err := tmux.command(ctx, socket, "set-option", "-g", "window-size", "latest").Run(); err != nil {
		return fmt.Errorf("set tmux window size: %w", err)
	}
	// An attach lasts as long as its user keeps it: tmux.Exec's default bound
	// would end the session under them.
	return pfmtmux.ExecAttached(ctx, tmux.Binary, filepath.Join(tmux.Dir, socket), "attach").Run()
}
