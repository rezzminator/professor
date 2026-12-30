package kill

import (
	"context"
	"errors"
	"fmt"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// indexRefresher is the finisher's post-exit index pass over every engine's
// roots. OpenCode's and omp's roots are passed too: a pass with none would mirror an
// empty store and read every chat of that engine as gone.
type indexRefresher struct {
	database      *store.Store
	claudeRoots   []string
	codexHomes    []string
	openCodeRoots []string
	ompRoots      []string
}

// Refresh runs the index pass. A *index.PartialError comes back as it is: the
// engines that indexed stand, and settlePostExitKill decides what a partial
// view may settle.
func (refresher indexRefresher) Refresh(ctx context.Context) error {
	indexer, err := index.NewWithRoots(refresher.database, paths.Values{}, map[pfmengine.ID][]string{
		pfmengine.Claude:   refresher.claudeRoots,
		pfmengine.Codex:    refresher.codexHomes,
		pfmengine.OpenCode: refresher.openCodeRoots,
		pfmengine.OMP:      refresher.ompRoots,
	})
	if err != nil {
		return err
	}
	_, err = indexer.Run(ctx, index.Options{})
	return err
}

// settlePostExitKill refreshes the index once the finisher is done with the
// pane, makes the standing kill permanent when the pane was seen gone, and
// then drops that kill when the refreshed index holds no transcript, rollout,
// OpenCode or omp session for the chat (store.DeleteOrphanedKill): a chat with
// nothing on disk lists nowhere, so its kill row hides nothing and would only
// stand in doctor as an orphan. A refresh that failed, whole or in part, or a
// native seat row still standing for the chat keeps the kill: absence is never
// read off a lookup that did not finish, and a seat row lists on its own.
func (finisher *Finisher) settlePostExitKill(ctx context.Context, args ExitArgs, landed bool, probeErr error) error {
	err := finisher.refresher.Refresh(ctx)
	whole := err == nil
	var partial *index.PartialError
	if errors.As(err, &partial) {
		// One failed engine keeps its prior rows; the others refreshed.
		obs.Logger(ctx).WarnContext(ctx, "kill: post-exit index refreshed partially", obs.FieldErr, err.Error())
		err = nil
	}
	if err != nil {
		return fmt.Errorf("refresh post-exit index: %w", err)
	}
	if !landed {
		return fmt.Errorf("kill-exit for %s: pane %s was never confirmed gone: %w", args.ID, args.PaneID, probeErr)
	}
	// The reassert never recreates a row an unkill removed during the refresh.
	if _, err := finisher.database.ReassertKill(ctx, args.ID); err != nil {
		return fmt.Errorf("record post-exit kill: %w", err)
	}
	if !whole {
		fmt.Fprintf(finisher.log,
			"pfm internal kill-exit %s: the post-exit index refresh was partial, so the kill row stays\n", args.ID)
		return nil
	}
	// A native seat row still standing (a pane gone before KillPane retired it)
	// lists from the fleet store whatever the index holds, so its kill still hides a row.
	seat, found, err := finisher.database.Shared().SeatBySession(ctx, args.ID)
	if err != nil {
		return fmt.Errorf("look up the native seat of %s before dropping its kill row: %w", args.ID, err)
	}
	if found && seat.Backend == herdrBackend {
		fmt.Fprintf(finisher.log,
			"pfm internal kill-exit %s: native seat %s still stands, so the kill row stays\n", args.ID, seat.SeatID)
		return nil
	}
	dropped, err := finisher.database.DeleteOrphanedKill(ctx, args.ID)
	if err != nil {
		return fmt.Errorf("drop the kill row of %s, which no index row holds: %w", args.ID, err)
	}
	if dropped {
		fmt.Fprintf(finisher.log,
			"pfm internal kill-exit %s: no transcript, rollout, OpenCode or omp session holds this chat, "+
				"so its kill row hides nothing; dropped it\n", args.ID)
	}
	return nil
}
