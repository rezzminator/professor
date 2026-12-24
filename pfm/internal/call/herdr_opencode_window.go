package call

import (
	"context"
	"errors"
	"fmt"
	"slices"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/herdr"
)

// openCodeWindowTarget reports a target naming an OpenCode window pfm did not
// start: no seat owns its pane, so the chat it shows is its one identity.
func openCodeWindowTarget(target Target) bool {
	return target.SeatID == "" && target.Name != "" && target.Engine == string(pfmengine.OpenCode)
}

// proveOpenCodeWindow proves target's pane still runs OpenCode and still shows
// the chat target names, by the terminal title OpenCode writes.
func proveOpenCodeWindow(ctx context.Context, target Target) error {
	panes, err := herdr.ReadTabPanes(ctx, target.SocketPath)
	var incomplete *herdr.IncompleteTabPanesError
	if err != nil && !errors.As(err, &incomplete) {
		return fmt.Errorf("prove OpenCode window %s: %w", target.Pane, err)
	}
	at := slices.IndexFunc(panes, func(pane herdr.TabPane) bool { return pane.Pane == target.Pane })
	if at < 0 {
		return errors.Join(fmt.Errorf("prove OpenCode window %s: the pane is not listed", target.Pane), err)
	}
	if !gather.OpenCodePaneShows(gather.OpenCodePaneName(panes[at].Title), target.Name) {
		return fmt.Errorf("prove OpenCode window %s: it shows %q, not %q", target.Pane, panes[at].Title, target.Name)
	}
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
