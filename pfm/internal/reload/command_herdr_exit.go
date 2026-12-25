package reload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// wait polls the seat until its new engine is up and proven to run the pending
// recipe, answering the exit dialog of the old one on the way.
func (n *nativeReload) wait(ctx context.Context, id string, oldPID int, run fleetdb.SeatRun, stderr io.Writer) error {
	var unprovable error
	dialogSeen := false
	values, err := paths.Resolve()
	if err != nil {
		return fmt.Errorf("native reload startup paths: %w", err)
	}
	pace := clock.Pace{
		Clock: n.options.Clock, Every: n.options.Poll,
		Wake: gather.GoneWake(gather.NewProcFS(values.ProcRoot), oldPID),
	}
	starting := false
	for attempt := 0; attempt < n.options.ExitTries+n.options.ExitGraceTries; {
		if err := ctx.Err(); err != nil {
			return err
		}
		pid, argv, _, err := n.process(ctx)
		// The old engine dying after /exit has no argv for a moment: read again.
		if unprovable = nil; errors.Is(err, errEngineUnprovable) {
			unprovable, err = err, nil
		}
		if err != nil {
			return err
		}
		// The row is read after the process it is judged with: a start the seat
		// host has failed since is never confirmed on the row before it.
		seat, found, err := n.db.Seat(ctx, id)
		if err != nil {
			return fmt.Errorf("read native reload startup: %w", err)
		}
		if !found || seat.HerdrSocket != n.target.SocketPath || seat.HerdrPane != n.target.Pane {
			return errors.New("native reload seat binding changed during startup")
		}
		// A retry starts in failed state; seat-host consumes Enter asynchronously.
		// Do not mistake the preceding attempt's row for this attempt's result.
		if seat.State == nativeReloadFailed &&
			(oldPID != 0 || attempt+1 == n.options.ExitTries+n.options.ExitGraceTries) {
			return fmt.Errorf("native reload new engine failed: %s", seat.LostNote)
		}
		// The seat host reapplies Remote Control under the seat's current name
		// at every start (RefreshRecipeRemoteControl): the new engine runs the
		// published recipe up to that one knob.
		if !seat.ReloadPending && seat.State == nativeSeatLive && pid > 0 && pid != oldPID &&
			slices.Equal(claudelaunch.RefreshRemoteControl(argv[1:], false, ""),
				claudelaunch.RefreshRemoteControl(run.Args, false, "")) {
			return nil
		}
		if unprovable == nil && pid != oldPID && !starting {
			// The old engine is gone: the seat host's next word on the row ends the wait.
			starting = true
			n.trail.Reach("dead", "old engine gone")
			pace.Wake = func() bool {
				now, found, err := n.db.Seat(ctx, id)
				return err == nil && found && (now.State != seat.State || now.ReloadPending != seat.ReloadPending)
			}
		}
		if pid == oldPID && oldPID != 0 {
			screen, err := n.pane().capture(ctx)
			if err != nil {
				return err
			}
			if pfmcall.ExitDialogOpen(screen) {
				if err := answerExitDialog(ctx, n.pane(), screen, n.request, &dialogSeen, stderr); err != nil {
					return err
				}
			}
			if pfmcall.ExitDialogOpen(screen) || composerShowsExit(screen) {
				if err := n.pane().key(ctx, "Enter"); err != nil {
					return fmt.Errorf("confirm native reload exit: %w", err)
				}
			}
		}
		full, err := pace.Next(ctx)
		if err != nil {
			return err
		}
		if full {
			attempt++
		}
	}
	if unprovable != nil {
		return unprovable
	}
	return errors.New("native reload new engine startup was not confirmed; seat-host retains the pending recipe")
}
