package picker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/kill"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/ui"
)

// reportKills is the receipt for hidden-state writes made while the picker was
// open. Hiding a resumable-only chat changes list visibility only; hiding a
// LIVE chat also ends it, through the same exit choreography `pfm chat kill`
// runs — the receipt still just says "hidden" either way, since visibility
// is the one outcome every ⌃X guarantees.
func reportKills(changes []ui.KillChange, stderr io.Writer) {
	hidden := 0
	for _, change := range changes {
		if !change.Killed {
			continue
		}
		hidden++
	}
	if hidden > 0 {
		fmt.Fprintf(stderr, "pfm ls: hidden %d\n", hidden)
	}
}

// killApplier performs a picker ⌃X hidden-state write the instant it is typed.
// Hiding a resumable-only row changes list visibility only; hiding a row
// carrying a live tmux address also ends it — kill.Manager runs the exit
// choreography itself once it sees the address, so this applier only forwards
// the row's own Socket/PaneID and never decides live-ness on its own.
//
// It reports failure by returning it, never by writing to stderr: Bubble Tea
// owns the terminal for as long as the picker is open.
func killApplier(
	ctx context.Context,
	database *store.Store,
	runtime pfmconfig.Runtime,
) (func(ui.KillChange) error, error) {
	manager, err := kill.New(database, fleet.KillDependencies(runtime))
	if err != nil {
		return nil, err
	}
	return func(change ui.KillChange) error {
		if !change.Killed {
			removed, err := manager.Unkill(ctx, change.ID)
			if err == nil && !removed {
				return fmt.Errorf("%s is not killed; nothing was unkilled", change.ID)
			}
			return err
		}
		request := kill.Request{
			ID: change.ID,
			// The picker was showing the row, so it vouches for the engine.
			Engine: change.Engine,
		}
		if change.Socket != "" && change.PaneID != "" {
			request.SocketName = change.Socket
			request.PaneID = change.PaneID
		}
		if _, err := manager.Kill(ctx, request); err != nil {
			return err
		}
		return nil
	}, nil
}

// dismissApplier clears a fired schedule's flag through the one door chat open
// uses, leaving the chat closed.
func dismissApplier(ctx context.Context, resolved paths.Values) func(compose.Row) error {
	return func(row compose.Row) error {
		return pfmchat.ClearSchedulesSeen(ctx, resolved, &row)
	}
}

func deactivateApplier(
	ctx context.Context,
	resolved paths.Values,
) func(compose.Row) error {
	return func(row compose.Row) error {
		if row.Backend == spawn.BackendHerdr {
			var diagnostic strings.Builder
			runtime := pfmconfig.Runtime{Paths: resolved}
			target := headless.Chat{
				Backend: row.Backend,
				SeatID:  row.SeatID,
				ID:      row.ID,
				Engine:  compose.EngineForKind(row.Kind),
				Socket:  row.Socket,
				Pane:    row.PaneID,
			}
			if code := pfmchat.EndResolved(ctx, target, io.Discard, &diagnostic, &runtime); code != 0 {
				return fmt.Errorf("native deactivate: %s", strings.TrimSpace(diagnostic.String()))
			}
			return nil
		}
		if row.Socket == "" {
			return errors.New("selected chat has no live server")
		}
		return endSoleChatServer(ctx, resolved, row)
	}
}

// endSoleChatServer ends row's tmux server through pfmchat.KillServer, which
// ends it only while row's pane is its sole pane. A picker row is a scan's
// view: a Codex or OpenCode row is one per process with no split check, and a
// Claude row counts only crumbed panes, so a row with no pane is refused.
func endSoleChatServer(ctx context.Context, resolved paths.Values, row compose.Row) error {
	if row.PaneID == "" {
		return fmt.Errorf(
			"chat %s has no pane on server %s to prove the server is its own: %w",
			row.ShownName(),
			row.Socket,
			pfmchat.ErrEndRefused,
		)
	}
	return pfmchat.KillServer(ctx, resolved, row.Socket, row.PaneID)
}
