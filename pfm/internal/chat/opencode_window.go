package chat

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// HandStarted reports an OpenCode chat in a Herdr window the user opened by
// hand: no seat stands behind it, so its pane is all pfm knows of it.
func HandStarted(chat headless.Chat) bool {
	return chat.Backend == spawn.BackendHerdr && chat.Engine == pfmengine.OpenCode && chat.SeatID == "" &&
		chat.Pane != ""
}

// refuseHandStarted refuses to do verb to a chat in the user's own window: with
// no seat, pfm can neither prove what it would stop nor start it again.
func refuseHandStarted(chat headless.Chat, verb string) error {
	if !HandStarted(chat) {
		return nil
	}
	return fmt.Errorf("OpenCode chat %s runs in Herdr pane %s, a window pfm did not start: %s it there",
		cmp.Or(chat.Name, chat.ID), chat.Pane, verb)
}

// handStartedOpenCode checks an OpenCode chat the roster found dead against the
// windows a user opened by hand before anyone calls it dead: it is that chat
// live when a window shows it, a *pfmcall.UnprovedOpenCodeWindow when one may,
// and an error when the windows could not be read.
func handStartedOpenCode(ctx context.Context, values paths.Values, chat headless.Chat) (headless.Chat, error) {
	if chat.Live || chat.Engine != pfmengine.OpenCode {
		return chat, nil
	}
	seats, err := fleetdb.ReadSeats(ctx, values)
	if err != nil {
		return chat, fmt.Errorf("look for the Herdr window of %s: %w", chat.Name, err)
	}
	socket, windows, err := fleet.HandOpenedWindows(ctx, values, seats)
	for i := range windows {
		if windows[i].Session.ID == chat.ID {
			chat.Backend, chat.SeatID, chat.Socket, chat.Session = spawn.BackendHerdr, "", socket, ""
			chat.Pane, chat.HerdrWorkspace = windows[i].Pane.Pane, windows[i].Pane.Workspace
			chat.Name, chat.Live = cmp.Or(chat.Name, windows[i].Session.Title), true
			return chat, nil
		}
	}
	for i := range windows {
		if slices.Contains(windows[i].Could, chat.ID) {
			return chat, &pfmcall.UnprovedOpenCodeWindow{
				Name: chat.Name, Pane: windows[i].Pane.Pane, Title: windows[i].Pane.Title, Could: len(windows[i].Could),
			}
		}
	}
	if err != nil {
		return chat, fmt.Errorf("look for the Herdr window of %s: %w", chat.Name, err)
	}
	return chat, nil
}

// windowSeat is the address of a hand-started chat's window, for the door that shows a seat's pane.
func windowSeat(chat headless.Chat) fleetdb.Seat {
	return fleetdb.Seat{
		Name: chat.Name, Engine: string(chat.Engine), SessionID: chat.ID,
		HerdrSocket: chat.Socket, HerdrPane: chat.Pane, HerdrWorkspace: chat.HerdrWorkspace,
	}
}

// targetOrWindow is Target, a chat it finds dead looked for in the user's own windows.
func targetOrWindow(ctx context.Context, name string, runtime *pfmconfig.Runtime) (headless.Chat, error) {
	chat, err := Target(ctx, name, runtime)
	if err != nil {
		return headless.Chat{}, err
	}
	values, err := targetPaths(runtime)
	if err != nil {
		return headless.Chat{}, err
	}
	return handStartedOpenCode(ctx, values, chat)
}

// windowTarget is target with what proves a hand-started chat's pane, which no seat owns.
func windowTarget(chat headless.Chat, target CallTarget) CallTarget {
	if HandStarted(chat) {
		target.Engine, target.ID, target.Name = string(chat.Engine), chat.ID, chat.Name
	}
	return target
}

// viewWindow opens a row whose chat is in the user's own window by showing that
// window; shown is false for any other row, which opens as it always did. A
// restored pane brings back its own chat: no other window has it.
func viewWindow(
	ctx context.Context, runtime pfmconfig.Runtime, row compose.Row, stdout, stderr io.Writer,
) (shown bool, code int) {
	if ctx.Value(restoredOpenKey{}) == true {
		return false, 0
	}
	chat, err := handStartedOpenCode(ctx, runtime.Paths, FromRow(row))
	if err == nil && !HandStarted(chat) {
		return false, 0
	}
	if err == nil {
		err = viewNative(ctx, windowSeat(chat), stdout, stderr)
	}
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat open: %v\n", err)
		return true, 1
	}
	return true, 0
}

// openedWindow answers a detached open of a chat that is open already, in the user's own window.
func openedWindow(
	ctx context.Context, runtime pfmconfig.Runtime, chat headless.Chat,
) (result action.OpenResult, open bool, err error) {
	if chat, err = handStartedOpenCode(ctx, runtime.Paths, chat); err != nil || !HandStarted(chat) {
		return action.OpenResult{}, false, err
	}
	return action.OpenResult{
		Name:   chat.Name,
		Socket: chat.Socket,
		Pane:   chat.Pane,
		State:  liveState,
		Detail: spawn.HerdrLocation(windowSeat(chat)),
	}, true, nil
}
