package hookentry

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// warn names what pfm could not keep of a chat that starts all the same.
func (birth seatBirth) warn(format string, args ...any) {
	fmt.Fprintf(birth.stderr, seatEngineVerb+": "+format+"\n", args...)
}

// recordLaunch keeps the account and cache mode the chat runs with, read from the environment it runs in.
func (birth seatBirth) recordLaunch(ctx context.Context, env paths.Env) {
	launch := fleetdb.Launch{SessionID: birth.session, Engine: birth.recipe.Engine}
	machine := birth.runtime.Config
	switch launch.Engine {
	case pfmengine.Claude:
		launch.Account = machine.AccountOwningConfigDir(env.Get("CLAUDE_CONFIG_DIR"))
		launch.Cache1H = slices.Contains(birth.run.Env, claudelaunch.PromptCacheEnv("1h"))
	case pfmengine.Codex:
		launch.Account = machine.CodexAccountOwningHome(env.Get("CODEX_HOME"))
	case pfmengine.OMP:
		launch.Account = machine.OMPAccountOwningHome(env.Get(pfmengine.MustLookup(launch.Engine).HomeEnv))
		if choice := action.OMPCacheIn(birth.run.Env); choice != nil {
			launch.Cache1H, launch.Cache5M = *choice, !*choice
		}
	}
	if launch.Account == 0 {
		return // an engine without a roster, or a home outside it: no account to show
	}
	if err := fleetdb.RecordLaunch(ctx, birth.runtime.Paths, launch, clock.Real.Now().Unix()); err != nil {
		birth.warn("record launch %s: %v", birth.session, err)
	}
}

// shared writes to pfm's shared state; a write that fails costs a warning, never the chat.
func (birth seatBirth) shared(ctx context.Context, what string, write func(*fleetdb.Store) error) {
	state := fleetdb.OpenSharedState(ctx, birth.runtime.Paths)
	if err := errors.Join(write(state), state.Close()); err != nil {
		birth.warn("%s: %v", what, err)
	}
}
