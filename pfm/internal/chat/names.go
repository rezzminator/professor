package chat

import (
	"context"
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// NameResolver is the composed fleet as call reads it: the name of the chat at
// a seat, and the paths its scan read.
type NameResolver struct {
	Runtime *pfmconfig.Runtime
}

// paths is the runtime's resolved paths — the ones its scan read — or the
// environment's when the resolver carries no runtime.
func (resolver NameResolver) paths() (paths.Values, error) {
	if resolver.Runtime != nil {
		return resolver.Runtime.Paths, nil
	}
	return paths.Resolve()
}

// SenderName is the roster read backwards for the chat at identity's seat —
// the name a peer's call resolves first. found=false is an answer: the seat
// is not in the roster, or its rows disagree; found with no name is a chat the
// roster lists under a stand-in, which signs with its id.
func (resolver NameResolver) SenderName(
	ctx context.Context,
	identity resolve.Identity,
) (string, bool, error) {
	rows, err := Rows(ctx, io.Discard, resolver.Runtime)
	if err != nil {
		return "", false, fmt.Errorf("name sender seat %s: %w", identity.Session, err)
	}
	seats := liveSeats(rows)
	_, listed := resolve.ResolveRosterSeat(RosterCandidates(seats), identity)
	for index := range seats {
		seats[index].Name = seats[index].GivenName()
	}
	name, _ := resolve.ResolveRosterSeat(RosterCandidates(seats), identity)
	return name, listed || name != "", nil
}

// liveSeats reduces the composed fleet to addressable live seats: live, not
// killed, on a socket, with a pane or session (or a native reservation whose
// pane has not been published yet). A killed seat
// never answers to its name — the name usually lives on in its replacement,
// and a tombstone must not turn that into an ambiguity.
func liveSeats(rows []compose.Row) []compose.Row {
	seats := make([]compose.Row, 0, len(rows))
	for index := range rows {
		row := rows[index]
		if !row.Kind.IsAddressable() || row.Killed || row.Socket == "" ||
			(row.PaneID == "" && row.SessionName == "" && (row.Backend != spawn.BackendHerdr || row.SeatID == "")) {
			continue
		}
		seats = append(seats, row)
	}
	return seats
}
