package hookentry

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/heal"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

const (
	seatEngineVerb = "pfm internal seat-engine"
	// crosschatChatEnv is the chat crosschat started this process for.
	crosschatChatEnv = "CROSSCHAT_CHAT"
)

// SeatEngine is what crosschat runs as the engine of every chat pfm starts, at its birth, its reload and its
// resume (chatrouter.SeatRecipe): in the chat's own terminal it keeps what pfm knows of the chat, its launch
// record first, and becomes the engine, args being the engine's own. In Herdr the pane becomes a native seat,
// whose host runs the engine and then leaves the user a shell; in tmux the server becomes a chat server and
// the engine is the pane's process.
func SeatEngine(args []string, stderr io.Writer, runtime config.Runtime, env paths.Env) int {
	return seatEngineWith(args, stderr, runtime, env, spawn.TmuxAdopter{
		TmuxDir: runtime.Paths.TmuxDir, Titles: &runtime.Config.Tmux.Titles,
	}, obs.Runner(deps.RealRunner{}))
}

func seatEngineWith(
	args []string, stderr io.Writer, runtime config.Runtime, env paths.Env, tmux serverAdopter, runner deps.Runner,
) int {
	if env == nil {
		env = paths.OSEnv{}
	}
	if err := launchSeatEngine(launchContext(), args, stderr, runtime, env, tmux, runner); err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", seatEngineVerb, err)
		return 1
	}
	return 0
}

// serverAdopter makes a chat's tmux server one of the fleet's (spawn.TmuxAdopter).
type serverAdopter interface {
	AdoptServer(ctx context.Context, spec spawn.ChatServer, pane string) error
}

// seatBirth is one start of a chat's engine as the launcher sees it.
type seatBirth struct {
	recipe  chatrouter.SeatRecipe
	session string // the engine's session, else the id crosschat keeps the chat by
	run     fleetdb.SeatRun
	runtime config.Runtime
	stderr  io.Writer
}

func launchSeatEngine(
	ctx context.Context, args []string, stderr io.Writer, runtime config.Runtime, env paths.Env,
	tmux serverAdopter, runner deps.Runner,
) error {
	recipe, err := chatrouter.DecodeSeatRecipe(env.Get(chatrouter.EnvSeatRecipe))
	if err != nil {
		return err
	}
	birth := seatBirth{recipe: recipe, runtime: runtime, stderr: stderr}
	birth.session = cmp.Or(sessionOfArgs(recipe.Engine, args), env.Get(crosschatChatEnv))
	if birth.session == "" {
		return errors.New("neither its arguments nor " + crosschatChatEnv + " name the chat")
	}
	// A new chat, by what crosschat hands its engine, keeps the space it is born in; a later start has its own.
	born := recipe.Engine == pfmengine.Claude && slices.Contains(args, claudelaunch.FlagSessionID) ||
		sessionOfArgs(recipe.Engine, args) == ""
	args = birth.resumable(ctx, args, env)
	directory, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("find the chat's folder: %w", err)
	}
	var assigned []string
	for _, name := range append(slices.Clone(recipe.Env), crosschatChatEnv) {
		if value := env.Get(name); value != "" {
			assigned = append(assigned, name+"="+value)
		}
	}
	birth.run = fleetdb.SeatRun{
		Binary: recipe.Binary, Args: args, CWD: directory, CostLedger: recipe.CostLedger,
	}.WithEnvDelta(assigned, append(slices.Clone(recipe.Unset), chatrouter.EnvSeatRecipe))
	birth.recordLaunch(ctx, env)
	if recipe.Space != "" && born {
		birth.shared(ctx, "record the chat's space", func(state *fleetdb.Store) error {
			return state.SetSpace(ctx, birth.session, recipe.Space, clock.Real.Now().Unix())
		})
	}
	here := resolve.CallerEnvironmentFrom(env)
	turn := headlessTurn(recipe.Engine, args)
	if !turn && recipe.Terminal == spawn.BackendHerdr {
		return birth.inHerdr(ctx, spawn.BackendChoice{
			Backend: spawn.BackendHerdr, HerdrSocket: here.HerdrSocket, HerdrPane: here.HerdrPane,
			HerdrWorkspace: env.Get(herdr.EnvWorkspace), InPlace: true,
		})
	}
	if turn {
		// A scheduled turn brings a killed chat back, as opening it does.
		if _, err := (chatrouter.Verbs{Warnings: stderr}).LedgerUnkill(ctx, birth.session); err != nil {
			fmt.Fprintf(stderr, "%s: lift the kill of %s: %v\n", seatEngineVerb, birth.session, err)
		}
	} else {
		birth.inTmux(ctx, here.TmuxSocket(), here.TMUXPane, tmux)
	}
	path, argv, err := birth.command(runner, args, here.TmuxSocket())
	if err != nil {
		return err
	}
	// pfm's Claude launcher runs the binary in place under this mark: this pane is already the chat's.
	environ := append(birth.run.Environ(claudelaunch.WithoutCodexToolShell(herdr.StripPane(os.Environ()))),
		claudelaunch.LaunchPassThroughEnv+"=1")
	if err := LaunchExec(path, argv, environ); err != nil {
		return fmt.Errorf("start %s: %w", recipe.Binary, err)
	}
	return nil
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

// headlessTurn reports whether crosschat runs one turn of a closed chat, a schedule's or a waking call's: it has
// no terminal of its own, and the one in its environment is of whoever ran the command that woke it.
func headlessTurn(engine pfmengine.ID, args []string) bool {
	verb := map[pfmengine.ID]string{pfmengine.Claude: "-p", pfmengine.Codex: codexExec, pfmengine.OpenCode: "run"}[engine]
	return len(args) > 0 && args[0] == verb
}

// sessionOfArgs is the conversation crosschat's arguments name, "" for a new one whose engine picks its own id.
func sessionOfArgs(engine pfmengine.ID, args []string) string {
	if engine == pfmengine.Codex && len(args) > 0 && args[0] == codexExec {
		args = args[1:]
	}
	switch {
	case engine == pfmengine.Claude:
		session, _, _ := action.LauncherIdentity(args)
		return session
	case engine == pfmengine.Codex:
		return codexResumed(args)
	case engine == pfmengine.OpenCode && !slices.Contains(args, "--fork"):
		if at := slices.Index(args, "-s"); at >= 0 && at+1 < len(args) {
			return args[at+1]
		}
	}
	return ""
}

// resumable is args as the engine can resume them: a Codex conversation has its history index repaired first,
// and a Claude chat never prompted, which has no conversation, starts anew under its id.
func (birth seatBirth) resumable(ctx context.Context, args []string, env paths.Env) []string {
	switch birth.recipe.Engine {
	case pfmengine.Codex:
		if sessionOfArgs(birth.recipe.Engine, args) != "" {
			if done := heal.Thread(ctx, env.Get("CODEX_HOME"), birth.session); done != "" {
				fmt.Fprintln(birth.stderr, done)
			}
		}
	case pfmengine.Claude:
		// crosschat's own resume comes first; one a person typed is Claude's to answer.
		if len(args) > 1 && args[0] == claudelaunch.FlagResume && args[1] == birth.session &&
			pfmchat.ClaudeNeverPrompted(ctx, birth.runtime, pfmengine.Claude, birth.session, birth.stderr) {
			args = slices.Clone(args)
			args[0] = claudelaunch.FlagSessionID
		}
	}
	return args
}
