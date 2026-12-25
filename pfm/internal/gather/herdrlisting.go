package gather

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// herdrProbeLimit bounds how many Herdr exchanges one listing holds open at once.
const herdrProbeLimit = 8

// probeHerdrSeatRows retains every live native seat, including unreachable ones.
// One pane listing per socket serves all its seats for this invocation.
func probeHerdrSeatRows(ctx context.Context, seats []fleetdb.Seat) []HerdrSeat {
	type snapshot struct {
		cwd     map[string]string
		listing *herdrListing
		err     error
	}
	out := make([]HerdrSeat, 0)
	sockets := make(map[string]*snapshot)
	addresses := make([]string, 0)
	probed := func(seat *fleetdb.Seat) bool { return seat.Backend == nativeHerdrBackend && seat.State == "live" }
	for i := range seats {
		if address := seats[i].HerdrSocket; probed(&seats[i]) && sockets[address] == nil {
			sockets[address] = &snapshot{}
			addresses = append(addresses, address)
		}
	}
	eachConcurrently(len(addresses), herdrProbeLimit, func(index int) {
		address := addresses[index]
		current := sockets[address]
		current.cwd, current.listing, current.err = probeHerdrPanes(ctx, address)
		if current.err != nil {
			label := "HERDR ERROR"
			var transport *net.OpError
			if errors.As(current.err, &transport) {
				label = "HERDR UNREACHABLE"
			}
			current.err = fmt.Errorf("%s %s: %w", label, address, current.err)
		}
	})
	for i := range seats {
		seat := seats[i]
		if !probed(&seat) {
			continue
		}
		current := sockets[seat.HerdrSocket]
		row := HerdrSeat{Seat: seat, Err: current.err, snapshot: current.listing, directories: current.cwd}
		if row.Err == nil {
			if cwd, present := current.cwd[seat.HerdrPane]; present {
				row.CWD = cwd
			} else {
				row.Err = fmt.Errorf(
					"HERDR ERROR %s: pane_not_found: pane %q not present in pane.list",
					seat.HerdrSocket,
					seat.HerdrPane,
				)
			}
		}
		out = append(out, row)
	}
	return out
}

// probeHerdrPanes consumes canonical pane identities and their optional CWDs
// from the same producer snapshot; it never adds per-seat round trips.
func probeHerdrPanes(ctx context.Context, socket string) (map[string]string, *herdrListing, error) {
	body, err := herdr.SeatRequest(ctx, socket, "pane.list", struct{}{})
	if err != nil {
		return nil, nil, err
	}
	panes, err := herdr.ParsePanes(body)
	if err != nil {
		return nil, nil, err
	}
	cwd := make(map[string]string, len(panes))
	for i := range panes {
		pane := &panes[i]
		if pane.PaneID == "" {
			return nil, nil, fmt.Errorf("pane.list: entry %d is missing pane_id", i)
		}
		if _, duplicate := cwd[pane.PaneID]; duplicate {
			return nil, nil, fmt.Errorf("pane.list: duplicate pane_id %q", pane.PaneID)
		}
		cwd[pane.PaneID] = pane.Directory()
	}
	return cwd, &herdrListing{panes: panes, unproven: provenHerdrPanes(panes)}, nil
}

// ProbeHerdrSeats returns only proved pane data; unknown and dead seats remain
// visible diagnostics, never recycled occupant metadata. One listing per socket.
// A positively dead seat reads as lost (non-live), and a writable listing
// retires it durably; unknown evidence stays live with its error, so callers
// count it as a failure.
func ProbeHerdrSeats(ctx context.Context, values paths.Values, seats []fleetdb.Seat, readOnly bool) []HerdrSeat {
	open := fleetdb.OpenSharedState
	if readOnly {
		open = fleetdb.OpenSharedStateReadOnly
	}
	db := open(ctx, values)
	proc := NewProcFS(values.ProcRoot)
	rows := proveHerdrSeats(ctx, db, proc, probeHerdrSeatRows(ctx, seats), readOnly)
	if err := db.Close(); err != nil {
		for i := range rows {
			rows[i].Err = errors.Join(rows[i].Err, fmt.Errorf("close seat listing state: %w", err))
		}
	}
	return rows
}

// herdrProof is one answered row's settled proof (settleHerdrRow).
type herdrProof struct {
	canonical fleetdb.Seat
	owned     bool
	err       error
}

func proveHerdrRow(ctx context.Context, db *fleetdb.Store, proc ProcFS, row *HerdrSeat, readOnly bool) *herdrProof {
	canonical, owned, err := settleHerdrRow(ctx, db, row, func(seat fleetdb.Seat) (fleetdb.Seat, bool, error) {
		return proveHerdrSeatSnapshot(ctx, db, proc, seat, row.snapshot, readOnly)
	})
	return &herdrProof{canonical: canonical, owned: owned, err: err}
}

// proveHerdrRowsAlone proves side by side, each at its index, the answered rows
// whose saved supervisor runs as their own seat-host: such a proof is mostly
// the wait for Herdr's answer, and reads and writes its own seat alone. Any
// other row stays nil: a legacy supervisor's proof compares every other seat,
// so it runs in listing order, after what the rows before it retired.
func proveHerdrRowsAlone(
	ctx context.Context, db *fleetdb.Store, proc ProcFS, rows []HerdrSeat, readOnly bool,
) []*herdrProof {
	proofs := make([]*herdrProof, len(rows))
	eachConcurrently(len(rows), herdrProbeLimit, func(index int) {
		seat := &rows[index].Seat
		if rows[index].snapshot == nil || seat.SeatHostPID <= 0 {
			return
		}
		if argv, err := proc.Cmdline(seat.SeatHostPID); err == nil && exactSeatHost(argv, seat.SeatID) {
			proofs[index] = proveHerdrRow(ctx, db, proc, &rows[index], readOnly)
		}
	})
	return proofs
}

func proveHerdrSeats(
	ctx context.Context,
	db *fleetdb.Store,
	proc ProcFS,
	rows []HerdrSeat,
	readOnly bool,
) []HerdrSeat {
	proofs := proveHerdrRowsAlone(ctx, db, proc, rows, readOnly)
	kept := rows[:0]
	for i := range rows {
		row := rows[i]
		if row.snapshot == nil {
			// The socket did not answer (row.Err says how): the row stays that
			// failure unless the seat is gone or its supervisor positively dead.
			canonical, gone, reason, err := unansweredHerdrSeat(ctx, db, proc, row.Seat, herdr.SocketFileGone(row.Err))
			switch {
			case errors.Is(err, ErrHerdrSeatGone):
				continue
			case err != nil:
				row.Err = errors.Join(row.Err, err)
			case gone && canonical.HerdrPane == "":
				if row.Err = retireFailedHerdrBirth(ctx, db, canonical, readOnly); row.Err == nil {
					continue // a reservation that never named a pane: a failed birth, never a chat
				}
			case gone:
				listDeadHerdrSeat(ctx, db, &row, canonical, readOnly, reason)
			}
			kept = append(kept, row)
			continue
		}
		// A failed proof made side by side is made again here, in listing order: an
		// earlier row's retirement may have freed the pane its write was refused for.
		proof := proofs[i]
		if proof == nil || proof.err != nil {
			proof = proveHerdrRow(ctx, db, proc, &row, readOnly)
		}
		canonical, owned, err := proof.canonical, proof.owned, proof.err
		row.CWD = ""
		switch {
		case errors.Is(err, ErrHerdrSeatGone):
			continue // ended or replaced while this listing read it: not listed
		case errors.Is(err, errHerdrBirthFailed):
			if row.Err = retireFailedHerdrBirth(ctx, db, canonical, readOnly); row.Err == nil {
				continue // a reservation that never named a pane: a failed birth, never a chat
			}
		case errors.Is(err, herdr.ErrSeatUnbound):
			continue // a reservation with no pane or no supervisor yet: not a chat yet
		case err != nil && canonical.EndPending && (herdr.PaneGone(err) || errors.Is(err, ErrHerdrPaneAbsent)):
			continue // its end worker closed the pane during this listing: the end is landing
		case errors.Is(err, ErrHerdrPaneAbsent) && canonical.SeatHostPID > 0:
			listClosedHerdrSeat(&row, canonical)
		case err != nil:
			row.Err = fmt.Errorf("HERDR ERROR %s: %w", row.Seat.HerdrSocket, err)
		case !owned:
			listDeadHerdrSeat(ctx, db, &row, canonical, readOnly, herdrHostExited)
		default:
			row.Seat = canonical
			row.CWD = row.directories[canonical.HerdrPane]
			row.Err = nil
		}
		kept = append(kept, row)
	}
	return kept
}
