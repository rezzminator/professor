package chat

import (
	"context"
	"io"
	"slices"
	"sync"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// ListInspected is List followed by every listed row's inspection
// (InspectSeat).
// The statuses and errors run parallel to the result's Rows.
func ListInspected(
	ctx context.Context,
	runtime *pfmconfig.Runtime,
	request ListRequest,
	now time.Time,
	warn io.Writer,
) (ListResult, []headless.Status, []error, error) {
	listed, err := List(ctx, runtime, request, warn)
	if err != nil {
		return ListResult{}, nil, nil, err
	}
	look := newNativeLook(ctx, runtime, listed.Rows)
	statuses, errs := inspectRows(ctx, runtime, look, listed.Rows, now)
	return listed, statuses, errs, look.close()
}

// inspectRows inspects rows several at a time; each answer stands at its row's index.
func inspectRows(
	ctx context.Context, runtime *pfmconfig.Runtime, look *nativeLook, rows []compose.Row, now time.Time,
) ([]headless.Status, []error) {
	statuses, errs := make([]headless.Status, len(rows)), make([]error, len(rows))
	slots := make(chan struct{}, inspectLimit)
	var inspecting sync.WaitGroup
	for index := range rows {
		slots <- struct{}{}
		inspecting.Go(func() {
			defer func() { <-slots }()
			statuses[index], errs[index] = inspectTarget(
				ctx, runtime, look, FromRow(rows[index]), now, nil, transcript.StateReader())
		})
	}
	inspecting.Wait()
	return statuses, errs
}

// inspectLimit bounds how many rows one listing inspects at once: most of an
// inspection is the wait for Herdr's or tmux's answer.
const inspectLimit = 8

// nativeLook is what one listing's Herdr rows are inspected from: one shared
// state store and one look at each Herdr server (pfmcall.TargetLook). A nil one
// reads both for every question.
type nativeLook struct {
	state   *fleetdb.Store
	targets *pfmcall.TargetLook
}

// newNativeLook is nil when no row is a Herdr seat, or when the runtime cannot
// be loaded: each row then reads for itself and reports that failure as its own.
func newNativeLook(ctx context.Context, runtime *pfmconfig.Runtime, rows []compose.Row) *nativeLook {
	if !slices.ContainsFunc(rows, func(row compose.Row) bool { return row.Backend == spawn.BackendHerdr }) {
		return nil
	}
	effective, err := pfmconfig.RuntimeOrDefault(runtime)
	if err != nil {
		return nil
	}
	state := fleetdb.OpenSharedState(ctx, effective.Paths)
	return &nativeLook{state: state, targets: pfmcall.NewTargetLook(ctx, state)}
}

func (look *nativeLook) close() error {
	if look == nil {
		return nil
	}
	return look.state.Close()
}

func (look *nativeLook) prove(ctx context.Context, target pfmcall.Target) (pfmcall.Target, error) {
	if look == nil {
		return pfmcall.ProveHerdrTarget(ctx, target)
	}
	return look.targets.Prove(ctx, target)
}

func (look *nativeLook) seat(
	ctx context.Context, runtime pfmconfig.Runtime, id, seatID string,
) (fleetdb.Seat, bool, error) {
	if look == nil {
		return nativeSeat(ctx, runtime, id, seatID)
	}
	return nativeSeatIn(ctx, look.state, id, seatID)
}
