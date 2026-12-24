package chatrouter

import (
	"context"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/agentrole"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// LaunchDoors are runRun's own resolvers, which live with pfm's command line: the project directory
// of a requested --cwd, and the engine and account of --engine and --account.
type LaunchDoors struct {
	Dir           func(requested string) (string, error)
	EngineAccount func(
		engine string, account int, machine pfmconfig.Config, primaryClaude int, envs ...paths.Env,
	) (pfmengine.ID, int, error)
}

// ResolveLaunch resolves `chat new`'s pfm-only inputs the way runRun does, with the same doors, into
// crosschat's general terms: the engine and account, the project directory, the account's home, and
// the binary, environment and engine arguments of pfm's own launch plan (its cache mode, harness
// prompt, model, effort and launch defaults), less the session id and name crosschat sets itself.
// ok false keeps the birth in pfm: a Herdr birth, a workbench (its engine pick, name pool and
// persona), OpenCode, --account or --cache (pfm's launch record carries them to its later readers,
// keyed by the session id pfm picks, and crosschat picks its own), or any input pfm's own run would
// refuse, so pfm says why.
func ResolveLaunch(ctx context.Context, parsed Parsed, runtime pfmconfig.Runtime, doors LaunchDoors) (Launch, bool) {
	if parsed.Has("account") || parsed.Has("cache") {
		return Launch{}, false
	}
	backend := parsed.Value("backend")
	if backend == "" {
		backend = runtime.Config.Chat.Backend
	}
	switch backend {
	case spawn.BackendTmux:
	case spawn.BackendAuto:
		birth, err := pfmchat.BirthBackend(ctx, "cli.new", backend)
		if err != nil || birth.Backend != spawn.BackendTmux {
			return Launch{}, false
		}
	default:
		return Launch{}, false
	}
	resolved := runtime.Paths
	directory, err := doors.Dir(resolved.ExpandHomeDir(parsed.Value("cwd")))
	if err != nil {
		return Launch{}, false
	}
	if _, found, err := workbench.Nearest(directory); err != nil || found {
		return Launch{}, false
	}
	fleetPrimary, err := fleet.PrimaryAccountOrImplicit(resolved, runtime.Config)
	if err != nil {
		return Launch{}, false
	}
	engine, selected, err := doors.EngineAccount(parsed.Value("engine"), 0, runtime.Config, fleetPrimary,
		paths.OSEnv{})
	if err != nil || engineName(engine) == "" || engine == pfmengine.OpenCode {
		return Launch{}, false
	}
	persona, _, err := action.LaunchPersona(directory, resolved.Home, engine, workbench.New)
	if err != nil || persona.Applies() || persona.ModelOr("") != "" || persona.EffortOr("") != "" {
		return Launch{}, false
	}
	harnessPath, _, err := agentrole.LoadHarnessPromptFor(engine, parsed.Value("harness-prompt"))
	if err != nil {
		return Launch{}, false
	}
	name := parsed.Value(keyName)
	if name == "" && len(parsed.Positional) > 0 {
		name = parsed.Positional[0]
	}
	if naming.ValidateLabel(name) != nil {
		return Launch{}, false
	}
	// pfm's model and effort, resolved and checked as runRun does (a Codex tier to its model id), reach
	// crosschat inside the engine arguments.
	plan, err := action.HeadlessRun(action.HeadlessRequest{
		Engine: engine, Name: name, CWD: directory, PromptChannel: harnessPath,
		Model: parsed.Value(keyModel), Effort: parsed.Value("effort"),
		Envs: persona.Envs, ClaudeSettings: persona.ClaudeSettings,
		Home: resolved.Home, PrimaryAccount: selected, Config: runtime.Config,
	})
	if err != nil || plan.SeatRun == nil {
		return Launch{}, false
	}
	launch := Launch{
		Engine: engineName(engine), Directory: directory, Bin: plan.SeatRun.Binary,
		Terminal: spawn.BackendTmux, Env: append(slices.Clone(plan.SeatRun.Env), terminalOwnedEnv()...),
		Args: withoutOwnArgs(plan.SeatRun.Args),
	}
	if engine != pfmengine.Claude {
		launch.Env = append(launch.Env, blankedOverlayEnv(runtime.Config, launch.Env)...)
	}
	if engine == pfmengine.Claude {
		if found, ok := runtime.Config.Account(selected); ok {
			launch.Home = found.ConfigDir
		}
	} else if found, ok := runtime.Config.CodexAccountByID(selected); ok {
		launch.Home = found.Home
	}
	return launch, true
}

// engineName is crosschat's name for engine (the spelling a person types), "" for one pfm does not know.
func engineName(engine pfmengine.ID) string {
	descriptor, err := pfmengine.Lookup(engine)
	if err != nil {
		return ""
	}
	return descriptor.LongName
}

// ownArgs are the engine flags crosschat sets itself on a new chat, each with its value.
var ownArgs = []string{claudelaunch.FlagSessionID, "--name", "-n"}

// terminalOwnedEnv is what a chat started in crosschat's terminal adds to pfm's plan: pfm's Claude
// launcher runs the binary in place (crosschat owns the terminal, so pfm never moves the chat into a
// seat of its own), and the launching chat's Herdr pane identity is blanked, so the new chat never
// reports as that pane.
func terminalOwnedEnv() []string {
	env := []string{claudelaunch.LaunchPassThroughEnv + "=1"}
	for _, name := range herdr.PaneEnv() {
		env = append(env, name+"=")
	}
	return env
}

// blankedOverlayEnv blanks each variable a Claude account's overlay sets that this process holds and
// env does not assign: crosschat unsets nothing, and the plan's Unset does not travel.
func blankedOverlayEnv(machine pfmconfig.Config, env []string) []string {
	var blanked []string
	for _, name := range machine.ForeignAccountEnv(0) {
		assigned := slices.ContainsFunc(env, func(entry string) bool { return strings.HasPrefix(entry, name+"=") })
		if !assigned && (paths.OSEnv{}).Get(name) != "" {
			blanked = append(blanked, name+"=")
		}
	}
	return blanked
}

// withoutOwnArgs is pfm's planned engine arguments less ownArgs.
func withoutOwnArgs(args []string) []string {
	kept := make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		if slices.Contains(ownArgs, args[index]) {
			index++
			continue
		}
		kept = append(kept, args[index])
	}
	return kept
}
