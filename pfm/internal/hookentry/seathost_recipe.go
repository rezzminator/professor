package hookentry

import (
	"context"
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/reload"
)

// currentMachine is the machine config as it stands now: a supervisor outlives
// the one it was started with.
func currentMachine(runtime config.Runtime) (config.Config, error) {
	if runtime.Config.Path == "" {
		return runtime.Config, runtime.ConfigError
	}
	return config.Load(
		runtime.Config.Path,
		runtime.Paths.Home,
		runtime.Paths.Roots[pfmengine.Claude],
		runtime.Paths.FirstRoot(pfmengine.Codex),
	)
}

// seatStartRun is the recipe this engine start of seat runs. The door that
// opened, restored or reloaded the chat rendered it just before; a retry of a
// failed start may come long after, so a resume is rendered from the current
// config again and saved, and one that cannot be is refused.
func seatStartRun(
	ctx context.Context,
	db *fleetdb.Store,
	seat fleetdb.Seat,
	runtime config.Runtime,
	stderr io.Writer,
) (fleetdb.SeatRun, error) {
	run, err := db.ReadSeatRun(seat.SeatID)
	if err != nil {
		return run, err
	}
	if seat.State == seatStateFailed && !seat.ReloadPending {
		current := runtime
		if current.Config, current.ConfigError = currentMachine(runtime); current.ConfigError != nil {
			current.Config = runtime.Config
		}
		if run, err = chat.RetriedLaunch(ctx, current, run, seat, stderr); err != nil {
			return run, err
		}
		if err := db.WriteSeatRun(seat.SeatID, run); err != nil {
			return run, err
		}
	}
	return refreshSeatRun(run, seat, runtime, stderr)
}

// refreshSeatRun is a seat's recorded recipe as this engine start runs it.
// Every start of a Herdr native seat (the first, a restore, a retry, a reload)
// passes here: the supervisor can outlive a preference change and restart
// without the restore door, so the pinned config is read again, Remote Control
// reapplied, the launch MCP file rewritten and a pruned Claude build replaced.
func refreshSeatRun(
	run fleetdb.SeatRun,
	seat fleetdb.Seat,
	runtime config.Runtime,
	stderr io.Writer,
) (fleetdb.SeatRun, error) {
	engine := pfmengine.ID(seat.Engine)
	machine := runtime.Config
	var policyErr error
	if engine == pfmengine.Claude && machine.Path != "" {
		machine, policyErr = currentMachine(runtime)
	}
	rendering := machine
	if policyErr != nil {
		rendering = runtime.Config
		run = reload.DisableRecipeRemoteControl(
			run,
			seat.Name,
			fmt.Sprintf("refresh seat launch preferences: %v", policyErr),
			stderr,
		)
	} else {
		run = reload.RefreshRecipeRemoteControl(run, engine, machine, seat.Name, stderr)
	}
	if engine != pfmengine.Claude {
		return run, nil
	}
	// A file that cannot be rewritten never blocks the start: Claude names a
	// missing one itself, and the seat's start failure carries its words.
	if err := claudelaunch.RefreshMCPFiles(run.Args, runtime.Paths.Home, rendering); err != nil {
		fmt.Fprintf(stderr, "pfm WARN: chat %q: launch MCP file not refreshed: %v\n", seat.Name, err)
		obs.Logger(context.Background()).Warn(
			"seat-host: launch MCP file not refreshed", obs.FieldChat, seat.Name, obs.FieldErr, err.Error(),
		)
	}
	var err error
	run.Binary, err = currentClaudeBinary(run.Binary, runtime.Paths.Home, machine.Claude.Binary)
	return run, err
}
