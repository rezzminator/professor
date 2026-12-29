package hookentry

import (
	"context"
	"time"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// seatHostCrosschat is the environment and runner a seat's start asks crosschat through; a test replaces it.
var seatHostCrosschat = func() (paths.Env, deps.Runner) { return paths.OSEnv{}, obs.Runner(deps.RealRunner{}) }

// replacedAskLimit bounds a start's one question: the chat's engine waits for it.
const replacedAskLimit = 5 * time.Second

// retireReplacedSeats retires the seats of this Herdr server that `reload --new` left behind: it records the
// old chat as replaced, then closes its pane, and Herdr kills that pane's host before it can retire its own
// seat. The new chat's start runs once that host is gone. A seat whose host runs, or whose chat crosschat
// does not call replaced, is kept for restoration, as is one the question could not be answered for.
func (birth seatBirth) retireReplacedSeats(ctx context.Context, choice spawn.BackendChoice, own string) {
	env, runner := seatHostCrosschat()
	verbs := chatrouter.NewVerbs(&birth.runtime, runner, env, birth.stderr)
	proc := gather.NewProcFS(birth.runtime.Paths.ProcRoot)
	birth.shared(ctx, "retire the seats of replaced chats", func(state *fleetdb.Store) error {
		seats, err := state.Seats(ctx)
		if err != nil {
			return err
		}
		var stale []fleetdb.Seat
		for index := range seats {
			seat := &seats[index]
			if seat.SeatID == own || seat.HerdrSocket != choice.HerdrSocket || seat.SessionID == "" ||
				seat.EndPending || seat.SeatHostPID <= 0 {
				continue
			}
			dead, err := gather.HerdrHostDead(proc, *seat)
			if err != nil {
				birth.warn("%v", err)
			}
			if dead {
				stale = append(stale, *seat)
			}
		}
		if len(stale) == 0 {
			return nil
		}
		asking, cancel := clock.WithTimeout(ctx, clock.Real, clock.Bound(replacedAskLimit))
		replaced, err := verbs.ReplacedSessions(asking)
		cancel()
		if err != nil {
			birth.warn("ask which chats were replaced, seats kept: %v", err)
			return nil
		}
		for index := range stale {
			seat := stale[index]
			if replaced[seat.SessionID] {
				retireEndedSeat(ctx, state, seat, seat, birth.stderr, birth.runtime)
			}
		}
		return nil
	})
}
