package hookentry

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// inHerdr reserves this pane's seat in place of the conversation's last one and becomes its host.
func (birth seatBirth) inHerdr(ctx context.Context, choice spawn.BackendChoice) error {
	var last fleetdb.Seat
	var found bool
	birth.shared(ctx, "read the chat's last seat", func(state *fleetdb.Store) (err error) {
		last, found, err = state.SeatBySession(ctx, birth.session)
		return err
	})
	if found && last.State == seatStateLost {
		var err error
		if birth.run.Args, err = birth.restricted(ctx, last.SeatID); err != nil {
			return err
		}
	}
	// A restored open left the seat rebound to this pane with no host: it keeps its identity, loss note and
	// branch, and only takes this launch's recipe.
	if found && last.State == seatStateLost && last.SeatHostPID == 0 &&
		last.HerdrSocket == choice.HerdrSocket && last.HerdrPane == choice.HerdrPane {
		run := birth.run
		binary, err := spawn.HerdrRequest{
			Paths: birth.runtime.Paths, Run: run, Seat: fleetdb.Seat{Engine: string(birth.recipe.Engine)},
		}.EngineBinary()
		if err != nil {
			return err
		}
		run.Binary = binary
		var written error
		birth.shared(ctx, "write the restored seat's recipe", func(state *fleetdb.Store) error {
			written = state.WriteSeatRun(last.SeatID, run)
			return written
		})
		if written != nil {
			return written
		}
		return execSeatHost(last.SeatID, birth.runtime)
	}
	name := cmp.Or(last.Name, birth.recipe.Name)
	reserved, err := spawn.ReserveHerdrSeat(ctx, spawn.HerdrRequest{
		Choice: choice, Paths: birth.runtime.Paths, Run: birth.run, UserNamed: name != "" && !birth.recipe.Automatic,
		Seat: fleetdb.Seat{SessionID: birth.session, Engine: string(birth.recipe.Engine), Name: name},
	})
	launchnotice.Print(birth.stderr, seatEngineVerb, reserved.Warnings)
	if err != nil {
		return err
	}
	if found {
		warning, err := spawn.RetireHerdrSeat(ctx, birth.runtime.Paths, last)
		if warning != "" {
			birth.warn("%s", warning)
		}
		if err != nil {
			birth.warn("%v", err)
		}
	}
	birth.retireReplacedSeats(ctx, choice, reserved.Seat.SeatID)
	if birth.recipe.BranchOf != "" {
		birth.shared(ctx, "record the branch", func(state *fleetdb.Store) error {
			return state.RecordBranchSeat(ctx, reserved.Seat.SeatID, birth.recipe.BranchOf, clock.Real.Now().Unix())
		})
	}
	return execSeatHost(reserved.Seat.SeatID, birth.runtime)
}

// inTmux makes the chat's tmux server one of the fleet's. A pane of any other server, crosschat's shared one
// or the user's own, is left as it is.
func (birth seatBirth) inTmux(ctx context.Context, socketPath, pane string, tmux serverAdopter) {
	socket := filepath.Base(socketPath)
	if pane == "" || !gather.IsChatSocketName(socket) {
		return
	}
	if err := tmux.AdoptServer(ctx, spawn.ChatServer{
		Socket: socket, ChatName: birth.recipe.Name, ChatNameAutomatic: birth.recipe.Automatic,
		Unnamed: pfmengine.MustLookup(birth.recipe.Engine).Short,
		Width:   action.HeadlessWidth, Height: action.HeadlessHeight, Tied: birth.recipe.Tied,
	}, pane); err != nil {
		birth.warn("%v", err)
	}
	// Codex and OpenCode name their session at the first turn, and no hook of pfm's would follow an omp chat's /new.
	if birth.recipe.Engine == pfmengine.Claude {
		if err := spawn.RecordTmuxSeat(ctx, birth.runtime.Paths, fleetdb.Seat{
			SessionID: birth.session, Engine: string(birth.recipe.Engine), Name: birth.recipe.Name,
			TmuxSocket: socket, TmuxPane: pane,
		}); err != nil {
			birth.warn("record the seat: %v", err)
		}
	}
	birth.shared(ctx, "record who started the chat", func(state *fleetdb.Store) error {
		now := clock.Real.Now().Unix()
		var err error
		if birth.recipe.Parent != "" {
			err = state.AddChild(ctx, fleetdb.KindNew, birth.recipe.Parent, socket, now)
		}
		if birth.recipe.BranchOf != "" {
			err = errors.Join(err, state.RecordBranchSeat(ctx, socket, birth.recipe.BranchOf, now))
		}
		return err
	})
}

// command is what a tmux pane runs with args: the engine, behind pfm's Claude launcher where the recipe names
// Claude Code itself, and for a launcher that waits for its end the shell line that tells it.
func (birth seatBirth) command(runner deps.Runner, args []string, socketPath string) (string, []string, error) {
	find := func(binary string) (string, error) {
		path, err := runner.LookPath(binary)
		if err != nil {
			return "", fmt.Errorf("find %s: %w", binary, err)
		}
		return path, nil
	}
	path, err := find(birth.recipe.Binary)
	if err != nil {
		return "", nil, err
	}
	argv := append([]string{birth.recipe.Binary}, args...)
	if birth.recipe.Real {
		words := append([]string{"internal", "launch", "--real", path, "--"}, args...)
		if path, argv, err = pfmCommand(birth.runtime, words...); err != nil {
			return "", nil, err
		}
	}
	if birth.recipe.Waiter == nil {
		return path, argv, nil
	}
	tmux, err := find(pfmtmux.Binary)
	if err != nil {
		return "", nil, err
	}
	shell, err := find("sh")
	if err != nil {
		return "", nil, err
	}
	argv[0] = path
	return shell, []string{"sh", "-c", awaited(*birth.recipe.Waiter, argv, tmux, socketPath)}, nil
}
