package fleet

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/tmux"
)

// liveSeat is the state of a durable seat whose engine runs.
const liveSeat = "live"

// NativeSeats reads the same durable native seats for every fleet surface.
// Non-live rows retain their failure without probing an address they no longer
// own; a positively dead seat arrives non-live from the probe and is such a row.
// A live omp seat names the chat it shows now (gather.FollowOMPSeats).
// Live probe failures, unknown ownership included, remain rows and scan errors.
// An OpenCode or omp chat in a window the user opened by hand is a live row
// beside them, with no seat id.
func NativeSeats(
	ctx context.Context,
	values paths.Values,
	readOnly bool,
) ([]gather.HerdrSeat, []string, error) {
	durable, err := fleetdb.ReadSeats(ctx, values)
	if err != nil {
		return nil, nil, fmt.Errorf("read durable seats: %w", err)
	}
	seats := probeSeats(ctx, values, durable, readOnly)
	var failures []string
	for index := range seats {
		if seats[index].Seat.State == liveSeat && seats[index].Err != nil {
			failures = append(failures, seats[index].Err.Error())
		}
	}
	for _, err := range gather.FollowOMPSeats(ctx, values, seats, readOnly) {
		failures = append(failures, err.Error())
	}
	seats, err = withOpenCodeWindows(ctx, values, seats)
	if err != nil {
		failures = append(failures, err.Error())
	}
	seats, err = withOMPWindows(ctx, values, seats)
	if err != nil {
		failures = append(failures, err.Error())
	}
	if !readOnly {
		if err := dropDeadTmuxSeats(ctx, values, durable); err != nil {
			failures = append(failures, err.Error())
		}
	}
	return seats, failures, nil
}

// dropDeadTmuxSeats removes the seat of each tmux chat whose server is gone. The engine's SessionEnd hook drops it
// otherwise, which a chat that died at its launch, or with its server, never ran. A server's socket name is never
// used twice.
func dropDeadTmuxSeats(ctx context.Context, values paths.Values, durable []fleetdb.Seat) error {
	var dead []string
	for index := range durable {
		if seat := &durable[index]; seat.Backend == spawn.BackendTmux && tmux.NothingListens(ctx, seat.TmuxSocket) {
			dead = append(dead, seat.SeatID)
		}
	}
	if len(dead) == 0 {
		return nil
	}
	state := fleetdb.OpenSharedState(ctx, values)
	var errs []error
	for _, id := range dead {
		errs = append(errs, spawn.DeleteTmuxSeat(ctx, state, id))
	}
	return errors.Join(append(errs, state.Close())...)
}

// probeSeats is each durable seat's row: a live one probed, any other with its loss.
func probeSeats(
	ctx context.Context, values paths.Values, durable []fleetdb.Seat, readOnly bool,
) []gather.HerdrSeat {
	seats := gather.ProbeHerdrSeats(ctx, values, durable, readOnly)
	for index := range durable {
		seat := &durable[index]
		if seat.Backend == "herdr" && seat.State != liveSeat {
			seats = append(seats, gather.HerdrSeat{
				Seat: *seat,
				Err:  fmt.Errorf("HERDR %s %s: %s", strings.ToUpper(seat.State), seat.HerdrSocket, seat.LostNote),
			})
		}
	}
	return seats
}

// ComposeNative composes view's rows from loaded data, the live snapshot and
// the native seats: the one door every scan and picker pass composes native
// seats through (Look.Rows, one open's read, goes to ComposeFleet straight). It enriches the seats (enrichNative) and composes; over
// default data (LoadDefaultData) whose live rows claim a chat, it recounts the
// hidden totals around those claims (store.HiddenChats.Counts) and swaps them
// into the output's counts, so a default frame counts what a full frame does.
// Every read failure is joined in the error beside an output still composed.
func ComposeNative(
	ctx context.Context,
	database *store.Store,
	environment Env,
	view compose.View,
	data Data,
	live gather.Snapshot,
	native []gather.HerdrSeat,
) (compose.Output, error) {
	data, enrichErr := enrichNative(ctx, database, data, native)
	output := ComposeFleet(environment, view, data, live, native...)
	claims := output.LiveClaims()
	if data.CachedCounts == nil || len(claims.Transcripts)+len(claims.Rollouts) == 0 {
		return output, enrichErr
	}
	counts := data.Hidden.Counts(claims)
	// compose adds CachedCounts to its own counts and reads them nowhere else
	// (compose.resumeCounters), so swapping the totals equals composing the
	// whole uncapped frame again.
	output.KilledCount += counts.Killed - data.CachedCounts.Killed
	output.SuppressedCount += counts.Suppressed - data.CachedCounts.Suppressed
	return output, enrichErr
}

// enrichNative adds only native identities omitted by the default load.
// Kills, OpenCode and omp sessions are already complete. A seat whose store read
// fails stays unenriched and is named in the joined error and marked
// TranscriptUnread in native, in place; the returned data always carries
// every other seat's enrichment.
func enrichNative(ctx context.Context, database *store.Store, data Data, native []gather.HerdrSeat) (Data, error) {
	if data.CachedCounts == nil || len(native) == 0 {
		return data, nil
	}
	transcripts := make(map[string]int, len(data.Transcripts))
	for index := range data.Transcripts {
		transcripts[data.Transcripts[index].UUID] = index
	}
	rollouts := make(map[string]struct{}, len(data.Rollouts))
	for index := range data.Rollouts {
		rollouts[data.Rollouts[index].ID] = struct{}{}
	}
	var failures []error
	for index := range native {
		seat := &native[index].Seat
		if seat.SessionID == "" {
			continue
		}
		switch pfmengine.ID(seat.Engine) {
		case pfmengine.Claude:
			// The whole continued-in chain: the seat carries its newest segment.
			if err := loadChain(ctx, database, &data, transcripts, seat.SessionID); err != nil {
				native[index].TranscriptUnread = true
				failures = append(failures, fmt.Errorf("native seat %s transcript: %w", seat.SeatID, err))
			}
		case pfmengine.Codex:
			if _, found := rollouts[seat.SessionID]; found {
				continue
			}
			rollout, found, err := database.Rollout(ctx, seat.SessionID)
			if err != nil {
				native[index].TranscriptUnread = true
				failures = append(failures, fmt.Errorf("native seat %s rollout: %w", seat.SeatID, err))
				continue
			}
			rollouts[seat.SessionID] = struct{}{}
			if found {
				data.Rollouts = append(data.Rollouts, rollout)
			}
		}
	}
	return data, errors.Join(failures...)
}

// nativeRead is one NativeSeats answer.
type nativeRead struct {
	seats    []gather.HerdrSeat
	failures []string
	err      error
}

// startNativeSeats probes the seats while the caller reads the index, and
// returns the wait for them: the probe is mostly time spent on other processes'
// answers.
func startNativeSeats(ctx context.Context, environment Env, request Request) func() nativeRead {
	done := make(chan nativeRead, 1)
	go func() {
		seats, failures, err := NativeSeats(ctx, environment.Paths, request.ReadOnly)
		done <- nativeRead{seats: seats, failures: failures, err: err}
	}()
	return sync.OnceValue(func() nativeRead { return <-done })
}

// composeNativeFleet is the shared native-read policy after a scan has loaded
// indexed data and, for a full scan, gathered its tmux snapshot, in request's
// view. Native database failure must never discard that healthy snapshot.
func composeNativeFleet(
	ctx context.Context,
	database *store.Store,
	environment Env,
	request Request,
	data Data,
	live gather.Snapshot,
	native nativeRead,
) (compose.Output, []string) {
	failures := native.failures
	if native.err != nil {
		failures = append(failures, native.err.Error())
	}
	// An unreadable continued-in chain or rollout leaves only its seat
	// unenriched: the scan error names it and every other row still composes.
	output, err := ComposeNative(ctx, database, environment, request.View, data, live, native.seats)
	if err != nil {
		failures = append(failures, err.Error())
	}
	return output, failures
}
