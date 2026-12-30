package call

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// UnprovedOpenCodeWindow is a chat that may stand in an OpenCode window which
// several chats could be: live, as far as pfm can tell, and not to be guessed at.
type UnprovedOpenCodeWindow struct {
	Name, Pane, Title string
	Could             int
}

func (window *UnprovedOpenCodeWindow) Error() string {
	return fmt.Sprintf(
		"OpenCode chat %q may be live in Herdr pane %s, but that window reads %q, which fits %d chats, "+
			"and its screen does not tell them apart. Give the chat its own name in that window (/rename), then use that name",
		window.Name, window.Pane, window.Title, window.Could,
	)
}

// handStartedTarget reports a target naming an OpenCode or omp window pfm did not
// start: no seat owns its pane, so the chat it shows is its one identity.
func handStartedTarget(target Target) bool {
	return target.SeatID == "" && target.ID != "" &&
		(target.Engine == string(pfmengine.OpenCode) || target.Engine == string(pfmengine.OMP))
}

// proveHandStarted proves target's pane still runs its engine and, for omp, whose
// session Herdr's integration names, target's own chat.
func proveHandStarted(ctx context.Context, values paths.Values, target Target) error {
	if target.Engine != string(pfmengine.OMP) {
		return proveOpenCodeWindow(ctx, target)
	}
	shown, err := gather.ReadHerdrOMPChat(ctx, target.SocketPath, target.Pane, values.Roots[pfmengine.OMP])
	if err != nil {
		return fmt.Errorf("prove omp window: %w", err)
	}
	if shown != target.ID {
		return fmt.Errorf("prove omp window %s: it shows chat %q, not %s", target.Pane, shown, target.ID)
	}
	runs, err := HerdrEngine(ctx, fleetdb.Seat{
		HerdrSocket: target.SocketPath, HerdrPane: target.Pane, Engine: target.Engine,
	})
	if err == nil && !runs {
		err = fmt.Errorf("prove omp window %s: omp is not in its foreground", target.Pane)
	}
	return err
}

// proveOpenCodeWindow proves target's pane still runs OpenCode.
func proveOpenCodeWindow(ctx context.Context, target Target) error {
	runs, err := HerdrEngine(ctx, fleetdb.Seat{
		HerdrSocket: target.SocketPath, HerdrPane: target.Pane, Engine: target.Engine,
	})
	if err != nil {
		return err
	}
	if !runs {
		return fmt.Errorf("prove OpenCode window %s: OpenCode is not in its foreground", target.Pane)
	}
	return nil
}

// proveOpenCodeSession proves the window of an OpenCode target shows the chat
// target names, or refuses: its owner may have opened another chat there, which
// OpenCode announces to no one. A target of no known chat, a window pfm started
// that has not said what it shows, and one whose chat no store pfm reads holds
// in a window proved to show none have nothing to compare; any other target
// passes only where the window shows its chat.
func proveOpenCodeSession(ctx context.Context, target Target) error {
	if target.Engine != string(pfmengine.OpenCode) || target.ID == "" {
		return nil
	}
	values, err := paths.Resolve()
	if err != nil {
		return fmt.Errorf("prove OpenCode window %s: resolve paths: %w", target.Pane, err)
	}
	windows, err := OpenCodeWindows(
		ctx,
		values,
		target.SocketPath,
		func(pane string) bool { return pane != target.Pane },
	)
	var incomplete *herdr.IncompleteTabPanesError
	if err != nil && !errors.As(err, &incomplete) {
		return fmt.Errorf("prove OpenCode window %s: %w", target.Pane, err)
	}
	if incomplete != nil && slices.Contains(incomplete.Skipped, target.Pane) {
		return fmt.Errorf("prove OpenCode window %s: %w", target.Pane, incomplete)
	}
	if len(windows) == 0 {
		if target.SeatID != "" {
			return nil
		}
		return errors.Join(fmt.Errorf("prove OpenCode window %s: it shows no OpenCode chat", target.Pane), err)
	}
	window := windows[0]
	if window.Session.ID == target.ID {
		return nil
	}
	if target.SeatID != "" {
		store, err := readOpenCodeLineages(ctx, values.Roots[pfmengine.OpenCode])
		if err != nil {
			return fmt.Errorf("prove OpenCode window %s: %w", target.Pane, err)
		}
		_, held := store.sessions[target.ID]
		if !held && window.Session.ID == "" {
			return nil // the seat still bears pfm's own id: OpenCode has not reported its chat's
		}
		if held && window.Home {
			texts, err := store.texts(ctx, []string{target.ID})
			if err != nil {
				return fmt.Errorf("prove OpenCode window %s: %w", target.Pane, err)
			}
			if len(texts[target.ID]) == 0 {
				return nil // nothing was said in it yet: the home screen is all it can show
			}
		}
	}
	name := cmp.Or(target.Name, target.ID)
	if slices.Contains(window.Could, target.ID) {
		return &UnprovedOpenCodeWindow{
			Name: name, Pane: target.Pane, Title: window.Pane.Title, Could: len(window.Could),
		}
	}
	return fmt.Errorf("prove OpenCode window %s: it shows %q, not %q",
		target.Pane, cmp.Or(window.Session.Title, window.Pane.Title), name)
}
