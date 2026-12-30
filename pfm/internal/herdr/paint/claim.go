package paint

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
)

// errUnusableTabClaim marks an agent_session pfm cannot read (undecodable,
// valueless or of an unknown kind): it proves nothing and vetoes nothing.
var errUnusableTabClaim = errors.New("unusable tab agent_session")

// tabPaneSession says whether the pane's agent_session names target. An omp claim is read as the chat its session
// file holds, since a new chat's row has no file yet; one naming no chat of ompRoots is an error: the pane shows
// something pfm does not know, so nothing may be painted on it.
func tabPaneSession(pane herdr.TabPane, target headless.Chat, ompRoots []string) (bool, error) {
	claim, named, err := gather.DecodeHerdrClaim(pane.Session)
	if err != nil {
		return false, fmt.Errorf("%w: %w", errUnusableTabClaim, err)
	}
	if !named {
		return false, nil
	}
	if claim.FromOMP() {
		chat, err := claim.OMPChat(ompRoots)
		if err != nil {
			return false, fmt.Errorf("tab %s: %w", pane.Tab, err)
		}
		return chat == target.ID, nil
	}
	switch claim.Kind {
	case gather.HerdrClaimID:
		return claim.Value == target.ID, nil
	case gather.HerdrClaimPath:
		if target.Path == "" {
			return false, fmt.Errorf("cannot verify tab session path %q without transcript path", claim.Value)
		}
		return filepath.Clean(claim.Value) == filepath.Clean(target.Path), nil
	default:
		return false, fmt.Errorf("%w: unsupported kind %q", errUnusableTabClaim, claim.Kind)
	}
}

// ompRoots are the omp agent directories pfm reads chats from.
func (reader *tabViewReader) ompRoots() []string {
	if reader.runtime == nil {
		return nil
	}
	return reader.runtime.Paths.Roots[pfmengine.OMP]
}

// staleTabClaim says the pane's agent_session names a chat whose own native
// seat was born in another terminal: Herdr kept a replaced chat's claim, so
// the claim never vetoes the seat that proves the pane's terminal. A claim
// pfm cannot place (another engine's path, an unknown chat) stands.
func (reader *tabViewReader) staleTabClaim(ctx context.Context, pane herdr.TabPane) (bool, error) {
	claim, _, err := gather.DecodeHerdrClaim(pane.Session)
	if err != nil {
		return false, fmt.Errorf("tab agent_session: %w", err)
	}
	chat := claim.Value
	if claim.FromOMP() {
		if chat, err = claim.OMPChat(reader.ompRoots()); err != nil {
			return false, fmt.Errorf("tab %s: %w", pane.Tab, err)
		}
	} else if claim.Kind != gather.HerdrClaimID {
		return false, nil
	}
	claimed, found, err := reader.seat(ctx, chat, "")
	if err != nil {
		return false, fmt.Errorf("read the native seat Herdr names in tab %s: %w", pane.Tab, err)
	}
	return found && claimed.HerdrTerminalID != "" && claimed.HerdrTerminalID != pane.Terminal, nil
}

// warnUnusableClaim names a pane's unusable claim, which never stops its tab.
func (reader *tabViewReader) warnUnusableClaim(target headless.Chat, pane herdr.TabPane, claimErr error) error {
	if _, err := fmt.Fprintf(
		reader.warn,
		"Herdr tab %s of %s: %v; the pane's terminal proves it\n",
		pane.Tab,
		target.ID,
		claimErr,
	); err != nil {
		return fmt.Errorf("persist tab claim failure: %w", errors.Join(claimErr, err))
	}
	return nil
}

// handStartedView is the tab of an omp chat its user typed into a Herdr pane, which no seat owns: the claim of
// Herdr's omp integration names the chat, and omp in the pane's foreground proves it runs. pfm alone names it.
func (reader *tabViewReader) handStartedView(
	target headless.Chat, socket string, pane herdr.TabPane,
) ([]herdr.TabDecoration, error) {
	named, err := tabPaneSession(pane, target, reader.ompRoots())
	if err != nil || !named {
		return nil, err
	}
	view := tabView(pane, "hand-started:"+target.ID)
	view.SoleNamer = true
	view.Validate = func(ctx context.Context) (bool, error) {
		return reader.engineRuns(ctx, fleetdb.Seat{
			HerdrSocket: socket, HerdrPane: pane.Pane, Engine: string(target.Engine),
		})
	}
	views := []herdr.TabDecoration{view}
	reader.previous[target.ID] = views
	return views, nil
}

// proveHandStartedPane is proof with a hand-started OpenCode or omp counted in: no seat owns that pane, so the
// engine in its foreground lets the status marks be painted on it. One pfm cannot read proves nothing.
func proveHandStartedPane(
	ctx context.Context, proof error, socket, pane string, engine func(context.Context, fleetdb.Seat) (bool, error),
) error {
	if !errors.Is(proof, herdr.ErrNotFleetPane) {
		return proof
	}
	for _, id := range []pfmengine.ID{pfmengine.OpenCode, pfmengine.OMP} {
		window := fleetdb.Seat{HerdrSocket: socket, HerdrPane: pane, Engine: string(id)}
		if runs, err := engine(ctx, window); err == nil && runs {
			return nil
		}
	}
	return proof
}
