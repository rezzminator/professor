package chatrouter

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// LaunchInput is one chat to start, its engine, account and folder already chosen.
type LaunchInput struct {
	Engine    pfmengine.ID
	Account   int
	Directory string
	Name      string // "" is a chat without a name
	Automatic bool   // pfm picked Name, no person did
	Cache1H   *bool  // nil is the account's own, for omp omp's default
	Model     string
	Effort    string
	// PromptChannel is the system prompt in place of the fleet's and the workbench's: a file for Claude, the
	// text for the others.
	PromptChannel string
	// Parent is the session of the chat that starts this one, BranchOf the session it is a fork of.
	Parent, BranchOf string
	// Resumed starts a stored conversation again, or forks one: the workbench's persona for a resumed chat.
	Resumed bool
	// Space is the Herdr space the chat is born in, kept for every later start.
	Space string
	// Terminal is spawn.BackendTmux or BackendHerdr.
	Terminal string
}

// Launch is pfm's full launch line in crosschat's general terms.
type Launch struct {
	Engine    pfmengine.ID
	Directory string
	Moved     bool     // Directory stands in for the chat's own, which is gone
	Home      string   // the account's engine home, "" for an engine without one
	Bin       string   // pfm's launcher (SeatRecipe)
	Model     string   // crosschat's own flags, so a later reload replaces them
	Effort    string   //
	Env       []string // K=V
	Args      []string // the engine's arguments pfm adds
	Warnings  []string
}

// launch is input resolved by pfm's own planner: its cache mode, fleet or workbench prompt, plugins, settings
// layers, model and effort, less the session id, the name and the prompt, which crosschat sets itself. A
// UsageError is a request its engine does not take; any other error a machine that cannot start it.
func (verbs Verbs) launch(input LaunchInput) (Launch, error) {
	launch, recipe, err := verbs.plan(input)
	if err != nil {
		return Launch{}, err
	}
	if launch.Bin, err = writeSeatLauncher(verbs.Runtime.Paths, verbs.Runtime.Config); err != nil {
		return Launch{}, err
	}
	if launch.Env, err = recipe.environ(launch.Env); err != nil {
		return Launch{}, err
	}
	return launch, nil
}

// plan is launch before its launcher: the launch line, less its Bin, and the recipe the launcher runs it by.
func (verbs Verbs) plan(input LaunchInput) (Launch, SeatRecipe, error) {
	machine, values := verbs.Runtime.Config, verbs.Runtime.Paths
	mode := workbench.New
	if input.Resumed {
		mode = workbench.Resume
	}
	persona, warnings, err := action.LaunchPersona(input.Directory, values.Home, input.Engine, mode)
	if err != nil {
		return Launch{}, SeatRecipe{}, UsageError{err}
	}
	launch := Launch{Engine: input.Engine, Directory: input.Directory}
	channel := input.PromptChannel
	if channel == "" && persona.Applies() {
		channel = persona.Body
		if input.Engine == pfmengine.Claude {
			channel = persona.Prompt
		}
	}
	if input.Engine != pfmengine.OpenCode { // OpenCode's plan reads the persona again and reports it
		launch.Warnings = warnings
	}
	if input.Engine == pfmengine.Codex {
		launch.Warnings = append(launch.Warnings, action.PersonaMirror(persona, input.Engine, values.Home, nil)...)
	}
	plan, err := action.HeadlessRun(action.HeadlessRequest{
		Engine: input.Engine, Name: cmp.Or(input.Name, naming.Unnamed), CWD: input.Directory, PromptChannel: channel,
		Model: persona.ModelOr(input.Model), Effort: persona.EffortOr(input.Effort),
		Envs: persona.Envs, ClaudeSettings: persona.ClaudeSettings,
		Home: values.Home, PrimaryAccount: input.Account, Cache1H: input.Cache1H, Config: machine,
	})
	if err != nil {
		return Launch{}, SeatRecipe{}, UsageError{err}
	}
	if plan.SeatRun == nil {
		return Launch{}, SeatRecipe{}, fmt.Errorf("%s has no launch plan", input.Engine)
	}
	launch.Warnings = append(launch.Warnings, plan.Warnings...)
	launch.Args = plan.SeatRun.Args
	if input.Name == "" { // the launcher of an unnamed Claude chat puts the flag back without a name
		launch.Args = claudelaunch.RefreshRemoteControl(launch.Args, false, "")
	}
	launch.Args, launch.Model, launch.Effort = splitOwnArgs(launch.Args)
	if input.Engine != pfmengine.OpenCode {
		if launch.Home, err = machine.RosterHome(input.Engine, input.Account); err != nil {
			return Launch{}, SeatRecipe{}, err
		}
	}
	if err := spawn.EngineReachable(verbs.Runner, plan.SeatRun.Binary); err != nil {
		return Launch{}, SeatRecipe{}, err
	}
	launch.Env = plan.SeatRun.Env
	return launch, SeatRecipe{
		Engine:     input.Engine,
		Binary:     plan.SeatRun.Binary,
		Name:       input.Name,
		Automatic:  input.Automatic,
		Terminal:   input.Terminal,
		CostLedger: plan.SeatRun.CostLedger,
		Unset:      plan.SeatRun.Unset,
		Parent:     input.Parent,
		BranchOf:   input.BranchOf,
		Space:      input.Space,
	}, nil
}

// flags are launch as the flags `new`, `branch` and `reload` share; its Args are their words after "--".
func (launch Launch) flags() map[string]any {
	flags := map[string]any{"bin": launch.Bin, flagEnv: launch.Env}
	for name, value := range map[string]string{
		"home": launch.Home, keyModel: launch.Model, flagEffort: launch.Effort,
	} {
		if value != "" {
			flags[name] = value
		}
	}
	return flags
}

// reloadFlags are flags, with the folder of a chat that had to move.
func (launch Launch) reloadFlags() map[string]any {
	flags := launch.flags()
	if launch.Moved {
		flags["directory"] = launch.Directory
	}
	return flags
}

// engineName is crosschat's name for engine (the spelling a person types), "" for one pfm does not know.
func engineName(engine pfmengine.ID) string {
	descriptor, err := pfmengine.Lookup(engine)
	if err != nil {
		return ""
	}
	return descriptor.LongName
}

// codexEffortKey is how pfm's plan spells a Codex effort, after -c.
const codexEffortKey = "model_reasoning_effort="

// splitOwnArgs is pfm's planned engine arguments less those crosschat sets itself on a chat, with the model
// and effort among them.
func splitOwnArgs(args []string) (kept []string, model, effort string) {
	for index := 0; index < len(args); index++ {
		value := ""
		if index+1 < len(args) {
			value = args[index+1]
		}
		switch flag := args[index]; {
		case flag == claudelaunch.FlagSessionID, flag == "--name", flag == "-n":
		case flag == "--model":
			model = value
		case flag == "--effort", flag == action.OMPThinkingFlag:
			effort = value
		case flag == "-c" && strings.HasPrefix(value, codexEffortKey):
			effort = strings.Trim(strings.TrimPrefix(value, codexEffortKey), `"`)
		case strings.HasPrefix(flag, "-") && value != "" && !strings.HasPrefix(value, "-"):
			kept = append(kept, flag, value)
		default:
			kept = append(kept, flag)
			continue
		}
		index++
	}
	return kept, model, effort
}
