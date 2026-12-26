package picker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/kill"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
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

// killApplier performs a picker ⌃X hidden-state write the instant it is typed: crosschat hides the chat and
// stops a running one. A running chat crosschat does not know is hidden and reported as still running
// when the scan knows no pane of it.
//
// It reports failure by returning it, never by writing to stderr: Bubble Tea
// owns the terminal for as long as the picker is open.
func killApplier(ctx context.Context, runtime pfmconfig.Runtime) func(ui.KillChange) error {
	return func(change ui.KillChange) error {
		var warnings strings.Builder
		verbs := newVerbs(&runtime, &warnings)
		err := applyKill(ctx, verbs, change)
		if err == nil && warnings.Len() > 0 {
			err = errors.New(strings.TrimSpace(warnings.String()))
		}
		return err
	}
}

func applyKill(ctx context.Context, verbs chatrouter.Verbs, change ui.KillChange) error {
	// A live pane with no session id (a booting process) is no chat crosschat holds: close it, record nothing.
	if change.Killed && change.ID == "" && change.PaneID != "" && !filepath.IsAbs(change.Socket) {
		socket := filepath.Join(verbs.Runtime.Paths.TmuxDir, change.Socket)
		return kill.TmuxKiller{}.KillPane(ctx, socket, change.PaneID)
	}
	target := change.ID
	if target == "" {
		var err error
		target, err = crosschatAddress(compose.Row{Socket: change.Socket, PaneID: change.PaneID}, verbs.Runtime.Paths)
		if err != nil {
			return err
		}
	}
	if change.Killed {
		_, err := verbs.Kill(ctx, target)
		if isUnknownChat(err) { // a chat from before crosschat: pfm's ledger alone holds it
			if err := verbs.LedgerKill(ctx, change.ID); err != nil {
				return err
			}
			if change.Live && change.PaneID == "" {
				return fmt.Errorf("%s is hidden but still running: crosschat does not know it", change.ID)
			}
			return nil
		}
		return err
	}
	_, err := verbs.Unkill(ctx, target)
	if isUnknownChat(err) {
		removed, ledgerErr := verbs.LedgerUnkill(ctx, change.ID)
		if ledgerErr == nil && !removed {
			return fmt.Errorf("%s is not killed; nothing was unkilled", change.ID)
		}
		return ledgerErr
	}
	return err
}

func isUnknownChat(err error) bool {
	var refusal pfmcall.Refusal
	return errors.As(err, &refusal) && refusal.Status == pfmcall.StatusNotFound
}

// dismissApplier clears a fired schedule's flag through the one door chat open
// uses, leaving the chat closed.
func dismissApplier(ctx context.Context, resolved paths.Values) func(compose.Row) error {
	return func(row compose.Row) error {
		return pfmchat.ClearSchedulesSeen(ctx, resolved, &row)
	}
}

// deactivateApplier ends a running chat and keeps it resumable.
func deactivateApplier(ctx context.Context, runtime pfmconfig.Runtime) func(compose.Row) error {
	return func(row compose.Row) error {
		if row.Socket == "" && row.Backend != spawn.BackendHerdr {
			return errors.New("selected chat has no live server")
		}
		target, err := crosschatAddress(row, runtime.Paths)
		if err != nil {
			return err
		}
		_, err = newVerbs(&runtime, io.Discard).End(ctx, target)
		return err
	}
}
