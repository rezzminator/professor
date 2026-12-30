package fleet

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/call"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// withOMPWindows adds to seats one live row for every omp a user typed into a pane of the Herdr server: a pane no
// live seat owns, where Herdr's omp integration names the chat and omp is in the foreground. It has no seat id, as
// withOpenCodeWindows' rows have none, and a dead seat of that chat leaves the list. No server is no window. A pane
// whose session pfm cannot read is an error beside the others' rows.
func withOMPWindows(
	ctx context.Context, values paths.Values, seats []gather.HerdrSeat,
) ([]gather.HerdrSeat, error) {
	socket, err := paths.HerdrServerSocket(paths.OSEnv{})
	if err != nil {
		return seats, fmt.Errorf("look for omp windows: %w", err)
	}
	panes, err := herdr.ListPanes(ctx, socket)
	if herdr.SocketGone(err) {
		return seats, nil
	}
	if err != nil {
		return seats, fmt.Errorf("look for omp windows: %w", err)
	}
	var errs []error
	for index := range panes {
		pane := &panes[index]
		if pane.Agent != herdr.Label(pfmengine.OMP) || slices.ContainsFunc(seats, func(seat gather.HerdrSeat) bool {
			return seat.Seat.State == liveSeat && seat.Seat.HerdrSocket == socket && seat.Seat.HerdrPane == pane.PaneID
		}) {
			continue
		}
		window := fleetdb.Seat{
			Backend: spawn.BackendHerdr, Engine: string(pfmengine.OMP), State: liveSeat,
			HerdrSocket: socket, HerdrPane: pane.PaneID, HerdrWorkspace: pane.WorkspaceID,
		}
		window.SessionID, err = gather.HerdrOMPChat(pane.AgentSession, values.Roots[pfmengine.OMP])
		runs := false
		if err == nil && window.SessionID != "" {
			// A pane Herdr just restored carries its session before its omp starts.
			runs, err = call.HerdrEngine(ctx, window)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("omp window %s: %w", pane.PaneID, err))
		}
		if !runs {
			continue
		}
		seats = slices.DeleteFunc(seats, func(seat gather.HerdrSeat) bool {
			return seat.Seat.State != liveSeat && seat.Seat.SessionID == window.SessionID
		})
		seats = append(seats, gather.HerdrSeat{CWD: pane.Directory(), Seat: window})
	}
	return seats, errors.Join(errs...)
}
