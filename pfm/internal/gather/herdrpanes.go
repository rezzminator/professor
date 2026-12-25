package gather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// decodeHerdrPanes reads a Herdr pane.list answer through its one parser
// (herdr.ParsePanes) and proves every pane's identity: a workspace-prefixed
// id, terminal and workspace, no id twice. A listing that fails any of these
// proves nothing about any pane in it, so it is an error, never an empty roster.
func decodeHerdrPanes(body json.RawMessage) ([]herdr.Pane, error) {
	panes, err := herdr.ParsePanes(body)
	if err != nil {
		return nil, err
	}
	return panes, provenHerdrPanes(panes)
}

// herdrListing is one pane.list answer, decoded once for every seat judged by
// it; unproven is why its identities prove nothing (provenHerdrPanes).
type herdrListing struct {
	panes    []herdr.Pane
	unproven error
}

func provenHerdrPanes(panes []herdr.Pane) error {
	seen := map[string]bool{}
	for index := range panes {
		pane := &panes[index]
		if pane.PaneID == "" || pane.TerminalID == "" || pane.WorkspaceID == "" ||
			!strings.HasPrefix(pane.PaneID, pane.WorkspaceID+":") || seen[pane.PaneID] {
			return errors.New("pane.list: malformed or duplicate pane identity")
		}
		seen[pane.PaneID] = true
	}
	return nil
}

// HerdrTerminalListed asks the Herdr server at socket whether a pane holding
// terminal is listed: one pane.list (herdr.ListPanes), its identities proved.
// A server that cannot answer, or answers malformed, is an error, never "not
// listed".
func HerdrTerminalListed(ctx context.Context, socket, terminal string) (bool, error) {
	panes, err := herdr.ListPanes(ctx, socket)
	if err != nil {
		return false, fmt.Errorf("list Herdr panes: %w", err)
	}
	if err := provenHerdrPanes(panes); err != nil {
		return false, err
	}
	for index := range panes {
		pane := &panes[index]
		if pane.TerminalID == terminal {
			return true, nil
		}
	}
	return false, nil
}

// ResolveHerdrSeat proves and persists the current address using the jail-aware
// process reader. Callers must refuse mutation on either an error or !owned.
func ResolveHerdrSeat(
	ctx context.Context,
	values paths.Values,
	seat fleetdb.Seat,
) (result fleetdb.Seat, owned bool, returnErr error) {
	db := fleetdb.OpenSharedState(ctx, values)
	defer func() { returnErr = errors.Join(returnErr, db.Close()) }()
	return proveHerdrSeatSnapshot(ctx, db, NewProcFS(values.ProcRoot), seat, nil, false)
}

// herdrSeatPane is the pane of panes seat lives in: the one holding its saved
// terminal (its saved pane when it has none); nil when none is listed.
func herdrSeatPane(seat fleetdb.Seat, panes []herdr.Pane) (*herdr.Pane, error) {
	var candidate *herdr.Pane
	for i := range panes {
		pane := &panes[i]
		matches := pane.PaneID == seat.HerdrPane
		if seat.HerdrTerminalID != "" {
			matches = pane.TerminalID == seat.HerdrTerminalID
		}
		if matches {
			if candidate != nil {
				return nil, fmt.Errorf("ownership pane.list: duplicate terminal identity")
			}
			candidate = pane
		}
	}
	return candidate, nil
}

// Blocked reports that Herdr reads the seat's agent as waiting on its owner (a
// question or a permission prompt open), from the same pane.list the probe read.
// A seat whose probe failed carries that error (Err) and reads false: its row
// shows the error, never a state.
func (row HerdrSeat) Blocked() bool {
	pane, found := row.pane()
	return found && paneBlocked(pane)
}

// AgentStatus is Herdr's whole read of the seat's agent (idle, working,
// blocked, …) from the same pane.list; "" when the probe failed or listed no
// such pane.
func (row HerdrSeat) AgentStatus() string {
	pane, _ := row.pane()
	return pane.AgentStatus
}

// pane is the seat's own pane in the pane.list the probe read.
func (row HerdrSeat) pane() (herdr.Pane, bool) {
	if row.Err != nil {
		return herdr.Pane{}, false
	}
	if row.snapshot == nil {
		return herdr.Pane{}, false
	}
	for index := range row.snapshot.panes {
		if row.snapshot.panes[index].PaneID == row.Seat.HerdrPane {
			return row.snapshot.panes[index], true
		}
	}
	return herdr.Pane{}, false
}

// HerdrBlockedPanes reads one Herdr socket's pane.list and names every pane
// whose agent Herdr reads as waiting on its owner, the read Blocked makes from
// a pass's snapshot: a parked picker re-reads it without a full pass.
func HerdrBlockedPanes(ctx context.Context, socket string) (map[string]bool, error) {
	_, listing, err := probeHerdrPanes(ctx, socket)
	if err != nil {
		return nil, err
	}
	blocked := make(map[string]bool, len(listing.panes))
	for index := range listing.panes {
		blocked[listing.panes[index].PaneID] = paneBlocked(listing.panes[index])
	}
	return blocked, nil
}

func paneBlocked(pane herdr.Pane) bool { return pane.AgentStatus == string(herdr.StateBlocked) }

// HerdrPaneHolder is the live seat that holds the pane, after retiring, as a scan does, one whose saved
// supervisor is proved dead: its pane is free for a birth or a rebind. A seat with no saved supervisor,
// a live one, or an end or reload in flight keeps the pane.
func HerdrPaneHolder(
	ctx context.Context,
	db *fleetdb.Store,
	proc ProcFS,
	socket, pane string,
) (fleetdb.Seat, bool, error) {
	owner, held, err := db.SeatByPane(ctx, socket, pane)
	if err != nil || !held || owner.SeatHostPID <= 0 || owner.SeatHostStart == 0 {
		return owner, held, err
	}
	dead, err := HerdrHostDead(proc, owner)
	if err != nil || !dead {
		return owner, true, err
	}
	retired, err := retireDeadHerdrSeat(ctx, db, owner, herdrHostExited)
	return retired, retired.State == herdrSeatLive, err
}
