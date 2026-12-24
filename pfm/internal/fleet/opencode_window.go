package fleet

import (
	"context"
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

// HandOpenedWindows reads the OpenCode windows of the Herdr server that no live
// seat of seats owns: the ones a user opened by hand. No Herdr server is no
// window. An error comes beside the windows it did not hide.
func HandOpenedWindows(
	ctx context.Context, values paths.Values, seats []fleetdb.Seat,
) (socket string, windows []call.OpenCodeWindow, err error) {
	if socket, err = paths.HerdrServerSocket(paths.OSEnv{}); err != nil {
		return "", nil, err
	}
	windows, err = call.OpenCodeWindows(ctx, values, socket, func(pane string) bool {
		return slices.ContainsFunc(seats, func(seat fleetdb.Seat) bool {
			return seat.State == liveSeat && seat.HerdrSocket == socket && seat.HerdrPane == pane
		})
	})
	if herdr.SocketGone(err) {
		return socket, nil, nil
	}
	return socket, windows, err
}

// withOpenCodeWindows adds to seats one live row for every hand-opened OpenCode
// window proved to show a chat. It has no seat id: nothing pfm holds can end or
// revive it. A dead seat of that chat leaves the list, since the chat runs.
func withOpenCodeWindows(
	ctx context.Context, values paths.Values, seats []gather.HerdrSeat,
) ([]gather.HerdrSeat, error) {
	owners := make([]fleetdb.Seat, len(seats))
	for i := range seats {
		owners[i] = seats[i].Seat
	}
	socket, windows, err := HandOpenedWindows(ctx, values, owners)
	for i := range windows {
		window := &windows[i]
		if window.Session.ID == "" {
			continue
		}
		seats = slices.DeleteFunc(seats, func(seat gather.HerdrSeat) bool {
			return seat.Seat.State != liveSeat && seat.Seat.SessionID == window.Session.ID
		})
		seats = append(seats, gather.HerdrSeat{CWD: window.Pane.Directory, Seat: fleetdb.Seat{
			Backend:        spawn.BackendHerdr,
			Engine:         string(pfmengine.OpenCode),
			State:          liveSeat,
			SessionID:      window.Session.ID,
			HerdrSocket:    socket,
			HerdrPane:      window.Pane.Pane,
			HerdrWorkspace: window.Pane.Workspace,
		}})
	}
	if err != nil {
		err = fmt.Errorf("look for OpenCode windows: %w", err)
	}
	return seats, err
}
