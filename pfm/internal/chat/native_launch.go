package chat

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/seatrecipe"
)

// nativeLaunch is the run a dead native seat relaunches with, rendered from the
// current config over what the chat keeps of saved, its last recipe
// (seatrecipe.RestoredSeatRun): its resume, or, for a chat opened and never
// prompted, a fresh start (fresh true). A seat's session id is provisional until
// its engine names a conversation: Claude Code writes no transcript before the
// first turn, and Codex and OpenCode report the real id only then, so a resume
// of such a chat ends on "No conversation found". Claude restarts under its own
// session id, and so does omp; Codex and OpenCode have no way to pick one and start a
// new session. The birth prompt is never resent. A launch that cannot be rendered is
// an error naming the chat, never the saved recipe.
func nativeLaunch(
	ctx context.Context,
	runtime config.Runtime,
	saved fleetdb.SeatRun,
	seat fleetdb.Seat,
	stderr io.Writer,
) (run fleetdb.SeatRun, fresh bool, err error) {
	name := cmp.Or(seat.Name, seat.SessionID, seat.SeatID)
	if runtime.ConfigError != nil {
		return run, false, notRendered(name, runtime.ConfigError)
	}
	fresh = NeverPrompted(ctx, runtime, pfmengine.ID(seat.Engine), seat.SessionID, saved.Env, stderr)
	run, err = seatrecipe.RestoredSeatRun(ctx, runtime, seat, saved, fresh || seat.SessionID == "", stderr)
	if err != nil {
		return fleetdb.SeatRun{}, false, notRendered(name, err)
	}
	run.Env = herdr.StripReporter(run.Env)
	if fresh {
		fmt.Fprintf(stderr, "pfm chat open: chat %s was never prompted; starting it fresh\n", seat.SessionID)
	}
	return run, fresh, nil
}

// notRendered is a relaunch refused because the current config renders none.
func notRendered(name string, cause error) error {
	return fmt.Errorf("chat %q: its launch cannot be rendered from the current config: %w", name, cause)
}

// RetriedLaunch is the run a seat host retries its failed seat with: a resume
// rendered again as nativeLaunch renders it, so a config fixed since the failure
// counts; any other recipe, a birth's with its prompt, as saved.
func RetriedLaunch(
	ctx context.Context,
	runtime config.Runtime,
	saved fleetdb.SeatRun,
	seat fleetdb.Seat,
	stderr io.Writer,
) (fleetdb.SeatRun, error) {
	resumes := false
	switch pfmengine.ID(seat.Engine) {
	case pfmengine.Claude:
		resumes = claudelaunch.ArgvResumesInPlace(saved.Args)
	case pfmengine.Codex:
		resumes = slices.Contains(saved.Args, action.CodexResume)
	case pfmengine.OpenCode:
		resumes = slices.Contains(saved.Args, "--session")
	case pfmengine.OMP:
		resumes = slices.Contains(saved.Args, action.OMPResumeFlag)
	}
	if !resumes {
		return saved, nil
	}
	var err error
	if seat.SessionID, err = resumedSession(ctx, runtime, seat, nil, stderr); err != nil {
		return fleetdb.SeatRun{}, err
	}
	run, _, err := nativeLaunch(ctx, runtime, saved, seat, stderr)
	return run, err
}
