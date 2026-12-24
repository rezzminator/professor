package resolve

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sync/errgroup"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/obs"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// TmuxResolver invokes tmux with an explicit socket pathname.
type TmuxResolver struct {
	Binary string
}

func (tmux TmuxResolver) ListPanes(
	ctx context.Context,
	socketPath string,
) ([]ResolvedPane, error) {
	format := strings.Join([]string{
		"#{session_name}",
		"#{pane_id}",
		"#{pane_current_command}",
		"#{window_name}",
	}, "\x1f")
	output, err := tmux.command(
		ctx,
		socketPath,
		"list-panes",
		"-a",
		"-F",
		format,
	).Output()
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSuffix(string(output), "\n"), "\n")
	panes := make([]ResolvedPane, 0, len(lines))
	for _, line := range lines {
		if line == "" {
			continue
		}
		// Either spelling of the control separator: see internal/tmux/format.go.
		fields := pfmtmux.FormatSplit(line, 4)
		if len(fields) != 4 {
			// One line tmux wrote in another shape costs that pane, never the server.
			obs.Logger(ctx).Warn("resolve.pane.skipped", obs.FieldSock, socketPath,
				obs.FieldErr, fmt.Sprintf("tmux returned %d fields in %q", len(fields), line))
			continue
		}
		panes = append(panes, ResolvedPane{
			SocketPath:     socketPath,
			SessionName:    fields[0],
			PaneID:         fields[1],
			CurrentCommand: fields[2],
			WindowName:     fields[3],
		})
	}
	return panes, nil
}

func (tmux TmuxResolver) CapturePane(
	ctx context.Context,
	socketPath, paneID string,
) (string, error) {
	output, err := tmux.command(
		ctx,
		socketPath,
		"capture-pane",
		"-t",
		paneID,
		"-p",
		"-J",
	).Output()
	return string(output), err
}

func (tmux TmuxResolver) command(
	ctx context.Context,
	socketPath string,
	arguments ...string,
) *pfmtmux.Cmd {
	// Dir stays empty: socketPath here is already the full pathname (kill's
	// shape, per Socket's own doc comment), and filepath.Join("", full)
	// returns full unchanged.
	return pfmtmux.Socket{Binary: tmux.Binary}.Command(ctx, socketPath, arguments...)
}

// paneReads bounds the tmux servers read at once for the caller's pane.
const paneReads = 16

func (identifier *Whoami) paneOwners(ctx context.Context) ([]PaneOwner, error) {
	entries, err := os.ReadDir(identifier.tmuxDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("look up the caller: list tmux sockets: %w", err)
	}
	var failures []error
	sockets := make([]string, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue // the server ended between the listing and the stat
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("look up the caller: stat tmux socket %s: %w", entry.Name(), err))
			continue
		}
		if info.Mode()&os.ModeSocket == 0 {
			continue
		}
		sockets = append(sockets, filepath.Join(identifier.tmuxDir, entry.Name()))
	}
	// A socket whose server ended refuses a connect at once, so tmux is run only
	// on the others, side by side.
	rows, errs := make([][]PaneOwner, len(sockets)), make([]error, len(sockets))
	var reading errgroup.Group
	reading.SetLimit(paneReads)
	for index, socketPath := range sockets {
		reading.Go(func() error {
			if refused := pfmtmux.Accepts(socketPath); errors.Is(refused, syscall.ECONNREFUSED) ||
				errors.Is(refused, syscall.ENOENT) {
				return nil
			}
			rows[index], errs[index] = identifier.owners.PaneOwners(ctx, socketPath)
			return nil
		})
	}
	_ = reading.Wait()
	for index, err := range errs {
		if err != nil && !gather.TmuxServerGone(err) {
			failures = append(
				failures,
				fmt.Errorf("look up the caller: read tmux panes on %s: %w", sockets[index], err),
			)
		}
	}
	return slices.Concat(rows...), errors.Join(failures...)
}
