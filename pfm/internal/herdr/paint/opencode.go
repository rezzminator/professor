package paint

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// openCodeWindows names tabs by the session an OpenCode window shows. OpenCode
// announces neither a session switch nor, when pfm did not start it, anything
// at all: the terminal title it writes is the one signal, and its store holds
// the whole title and the parent of a sub-agent's session. A window pfm did
// not start has no fleet row, so its decoration is made here, from the agent
// and state Herdr detects; a native seat's row keeps its own, renamed while
// the window shows another session than the seat's.
type openCodeWindows struct {
	panes func(context.Context, string) ([]herdr.TabPane, error)
	roots []string
	warn  io.Writer
	// last is what each terminal's window showed at the previous read.
	last map[string]openCodeWindow
}

// openCodeWindow is one window: the terminal title it wrote, the main session
// that title resolved to with its title (empty until one did), the tab name,
// and userName, the name once the user chose it (a rename, another session).
type openCodeWindow struct {
	shown, session, title, name, userName string
	seat                                  bool
}

// tabLook is how one read paints its tabs.
type tabLook struct {
	socket, mode string
	glyphs       herdr.TabGlyphs
	fresh        bool
}

// openCodeRuns: Herdr detects OpenCode in pane; a change of it reads the fleet again.
func openCodeRuns(pane *herdr.TabPane) bool { return pane.Agent == herdr.Label(pfmengine.OpenCode) }

// openCodeWindowTitle is an OpenCode pane's terminal title, "" for any other's.
func openCodeWindowTitle(pane *herdr.TabPane) string {
	if !openCodeRuns(pane) {
		return ""
	}
	return pane.Title
}

// proveOpenCodePane is a pane's proof with a hand-started OpenCode counted in:
// no seat owns that pane, so OpenCode in its foreground is what lets the status
// marks be painted on it. A foreground that cannot be read leaves proof as it is.
func proveOpenCodePane(
	ctx context.Context, proof error, socket, pane string, engine func(context.Context, fleetdb.Seat) (bool, error),
) error {
	if !errors.Is(proof, herdr.ErrNotFleetPane) {
		return proof
	}
	window := fleetdb.Seat{HerdrSocket: socket, HerdrPane: pane, Engine: string(pfmengine.OpenCode)}
	if runs, err := engine(ctx, window); err == nil && runs {
		return nil
	}
	return proof
}

// decorate returns decorations with every OpenCode window of the endpoint named.
func (windows *openCodeWindows) decorate(
	ctx context.Context, rows []compose.Row, decorations []herdr.TabDecoration, look tabLook,
) ([]herdr.TabDecoration, error) {
	panes, err := windows.panes(ctx, look.socket)
	if err != nil {
		return nil, fmt.Errorf("list OpenCode windows: %w", err)
	}
	seats := map[string]string{} // the session each live native seat's pane is bound to
	for i := range rows {
		if r := headless.FromRow(rows[i]); r.Live && r.Backend == spawn.BackendHerdr && r.Socket == look.socket {
			seats[r.Pane] = r.ID
		}
	}
	painted := slices.Clone(decorations) // the provider keeps the originals for its next read
	next := map[string]openCodeWindow{}
	for i := range panes {
		pane := &panes[i]
		last, known := windows.last[pane.Terminal]
		at := slices.IndexFunc(painted, func(d herdr.TabDecoration) bool { return d.Terminal == pane.Terminal })
		session, seated := seats[pane.Pane]
		title := openCodeWindowTitle(pane)
		if seated || at >= 0 && painted[at].State != headless.StateDead {
			if !seated || at < 0 || title == "" && (!known || !openCodeRuns(pane)) {
				continue
			}
			window, err := windows.read(ctx, pane, title, last, session, look.fresh)
			if err != nil {
				return nil, err
			}
			window.seat = true
			next[pane.Terminal] = window
			if window.session != "" && window.session != session {
				painted[at].Name = window.name
			}
			continue
		}
		window, state := last, headless.StateDead
		switch {
		case openCodeRuns(pane):
			if title != "" {
				if window, err = windows.read(ctx, pane, title, last, last.session, look.fresh); err != nil {
					return nil, err
				}
			}
			state = pane.State
		case pane.Agent != "" || !known || last.seat || at >= 0:
			continue // no OpenCode window, or one whose end its own chat paints
		}
		if window.name == "" {
			continue // the window has not said what it shows
		}
		window.seat = false
		next[pane.Terminal] = window
		d := tabView(*pane, "opencode:"+pane.Terminal)
		d.Name, d.UserName, d.UserKnown = window.name, window.userName, true
		d.State, d.Mode, d.Glyphs, d.SoleNamer = state, look.mode, look.glyphs, true
		// Herdr's own detection is the proof, and reconcileTab compares the pane again before it renames.
		d.Validate = func(context.Context) (bool, error) { return true, nil }
		if at >= 0 {
			painted[at] = d // the dead chat's pane runs OpenCode again
		} else {
			painted = append(painted, d)
		}
	}
	windows.last = next
	return painted, nil
}

// read is the window title names (prefer: the session to take of several). No
// session found keeps what it showed; a window that never resolved one takes the
// title, unless a sub-agent's, or cut short while the store could not be read.
func (windows *openCodeWindows) read(
	ctx context.Context, pane *herdr.TabPane, title string, last openCodeWindow, prefer string, fresh bool,
) (openCodeWindow, error) {
	if title == last.shown && !fresh {
		return last, nil
	}
	window := last
	window.shown = title
	if title == gather.OpenCodeUntitledPane {
		window.name = compose.NewOpenCodeName
		return window, nil
	}
	shown := gather.OpenCodePaneName(title)
	if shown == "" {
		return window, nil
	}
	session, found, err := windows.resolve(ctx, shown, pane.Directory, prefer)
	if err != nil {
		window.shown = "" // read again at the next read
		if _, writeErr := fmt.Fprintf(
			tabShutdown(windows.warn, nil, err),
			"Herdr tab title of OpenCode pane %s: %v\n",
			pane.Pane,
			err,
		); writeErr != nil {
			return last, fmt.Errorf("persist OpenCode title failure: %w", errors.Join(err, writeErr))
		}
	}
	switch {
	case !found && last.session == "" && !strings.HasSuffix(shown, " subagent)") &&
		(err == nil || !strings.HasSuffix(shown, "...")): // a failed read never shortens a tab's name
		window.name = shown // a store pfm does not read: the title is all there is
	case !found:
	case gather.OpenCodeUntitled(session.Title):
		window.name = compose.NewOpenCodeName
	default:
		if last.session != "" && (last.session != session.ID || last.title != session.Title) {
			// OpenCode titles a session once by itself: a later title is the
			// user's /rename, and another session is one he opened.
			window.userName = session.Title
		}
		window.session, window.title, window.name = session.ID, session.Title, session.Title
	}
	return window, nil
}

// resolve finds the main session behind a shown title: the titled session, or
// the one a sub-agent's session descends from. Among several it takes prefer,
// then one of the pane's directory, then the last updated.
func (windows *openCodeWindows) resolve(
	ctx context.Context, shown, directory, prefer string,
) (best index.OpenCodeSessionRows, found bool, err error) {
	top := -1
	var failures []error
	for _, root := range windows.roots {
		sessions, err := index.ReadOpenCodeLineage(ctx, root)
		if errors.Is(err, index.ErrNoOpenCodeStore) {
			continue
		}
		if err != nil {
			failures = append(failures, err)
		}
		byID := make(map[string]index.OpenCodeSessionRows, len(sessions))
		for i := range sessions {
			byID[sessions[i].ID] = sessions[i]
		}
		for i := range sessions {
			if !gather.OpenCodePaneShows(shown, sessions[i].Title) {
				continue
			}
			main, held := sessions[i], true
			for range sessions { // bounded: a parent loop ends too
				if main.ParentID == "" || !held {
					break
				}
				main, held = byID[main.ParentID]
			}
			rank := 0
			if main.Directory == directory {
				rank = 1
			}
			if main.ID == prefer {
				rank = 2
			}
			if held && main.ParentID == "" && rank > top {
				best, found, top = main, true, rank
			}
		}
	}
	return best, found, errors.Join(failures...)
}
