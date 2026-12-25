package call

import (
	"context"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TargetLook proves the targets of one listing as ProveHerdrTarget proves one,
// from one read of the durable owners and one look at each Herdr server.
type TargetLook struct {
	values paths.Values
	seats  []fleetdb.Seat
	look   *gather.HerdrLook
	err    error
}

// NewTargetLook reads the durable owners from state, which its caller holds
// open; a failed read is every Prove's error.
func NewTargetLook(ctx context.Context, state *fleetdb.Store) *TargetLook {
	values, err := paths.Resolve()
	if err != nil {
		return &TargetLook{err: fmt.Errorf("herdr ownership unproved: resolve paths: %w", err)}
	}
	seats, err := state.Seats(ctx)
	if err != nil {
		return &TargetLook{err: fmt.Errorf("herdr ownership unproved: read durable owners: %w", err)}
	}
	return &TargetLook{values: values, seats: seats, look: gather.NewHerdrLook(state, values)}
}

// Prove is ProveHerdrTarget from this look.
func (look *TargetLook) Prove(ctx context.Context, target Target) (Target, error) {
	if look.err != nil {
		return target, look.err
	}
	return proveHerdrTargetAmong(ctx, look.values, look.seats, target,
		func(seat fleetdb.Seat) (fleetdb.Seat, bool, error) { return look.look.Resolve(ctx, seat) })
}
