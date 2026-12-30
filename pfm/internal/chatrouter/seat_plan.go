package chatrouter

import (
	"cmp"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/agentrole"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// envCrosschatGiven names the variables a chat was started with, what its terminal merely inherited left out.
const envCrosschatGiven = "CROSSCHAT_ENV"

// envCrosschatName is the name crosschat gives a new or forked omp chat.
const envCrosschatName = "CROSSCHAT_NAME"

// SeatStart is one start of a chat by crosschat's own settings, as its launcher meets it.
type SeatStart struct {
	Engine    pfmengine.ID
	Session   string // the engine's, else crosschat's id of the chat
	Directory string
	Args      []string // crosschat's for the engine, a new chat's caller's among them
	Resumed   bool
	Primary   int    // the fleet's Claude account, for a chat started with none
	home      string // the engine home crosschat gave it, "" for none
}

// SeatPlan is that start as pfm launches it.
type SeatPlan struct {
	Recipe   SeatRecipe
	Env      []string // K=V, over the launcher's own
	Args     []string // the engine's: pfm's, then start's
	Warnings []string
}

// Over is env with the plan's variables over it.
func (plan SeatPlan) Over(env paths.Env) paths.Env { return planEnv{Env: env, set: plan.Env} }

type planEnv struct {
	paths.Env
	set []string
}

func (env planEnv) Get(name string) string {
	value, _ := env.Lookup(name)
	return value
}

func (env planEnv) Lookup(name string) (string, bool) {
	for _, entry := range env.set {
		if value, found := strings.CutPrefix(entry, name+"="); found {
			return value, true
		}
	}
	return env.Env.Lookup(name)
}

// PlanSeat plans start as `pfm chat new` plans its chats: on the account whose home crosschat names, with that
// account's launch line. What the caller asked for in crosschat's words stands: its model, effort and name, the
// variables it gave, a cache length in the engine's own variables, and `--agent NAME`, which starts the chat as
// that registered role. A home outside the roster runs the engine as crosschat asks for it, on no account of pfm's.
func (verbs Verbs) PlanSeat(start SeatStart) (SeatPlan, error) {
	descriptor, err := pfmengine.Lookup(start.Engine)
	if err != nil {
		return SeatPlan{}, err
	}
	var given []string // but for the home, which the account's plan sets
	for _, name := range crosschatGiven(verbs.Env) {
		if name == descriptor.HomeEnv {
			start.home = verbs.Env.Get(name)
			continue
		}
		given = append(given, name)
	}
	input := LaunchInput{
		Engine:    start.Engine,
		Directory: start.Directory,
		Resumed:   start.Resumed,
		Terminal:  spawn.BackendTmux,
	}
	if here := resolve.CallerEnvironmentFrom(verbs.Env); here.TMUX == "" && here.HerdrPane != "" {
		input.Terminal = spawn.BackendHerdr
	}
	ownWords := len(start.Args)
	if at := slices.Index(start.Args, "--"); at >= 0 { // the prompt follows
		ownWords = at
	}
	args, prompt := slices.Clone(start.Args[:ownWords]), start.Args[ownWords:]
	switch start.Engine {
	case pfmengine.OpenCode:
		input.Name = flagValue(args, "--title")
	case pfmengine.OMP: // no flag names an omp chat: crosschat hands its own extension the name
		input.Name = verbs.Env.Get(envCrosschatName)
		if err := action.CheckOMPArgs(args); err != nil {
			return SeatPlan{}, err
		}
		if flagValue(args, "--agent") != "" { // whatever the account, before omp meets a flag it does not know
			return SeatPlan{}, agentrole.ValidateSeatPromptPolicy(start.Engine, "")
		}
	default:
		input.Name = flagValue(args, "-n")
	}
	plan := SeatPlan{Recipe: SeatRecipe{
		Engine: start.Engine, Binary: descriptor.Binary, Name: input.Name, Terminal: input.Terminal,
	}}
	if input.Account = verbs.seatAccount(start); input.Account == 0 {
		plan.Args = start.Args
		plan.Env = envEntries(verbs.Env, append(given, descriptor.HomeEnv))
		return plan, nil
	}
	cacheAsked := claudelaunch.PromptCacheAsked
	if start.Engine == pfmengine.OMP {
		cacheAsked = action.OMPCacheAsked
	}
	input.Cache1H = cacheAsked(func(name string) string {
		if !slices.Contains(given, name) {
			return ""
		}
		return verbs.Env.Get(name)
	})
	args, input.Model = takeFlag(args, "--model", "-m")
	args, input.Effort = takeEffort(start.Engine, args)
	if args, input.PromptChannel, err = verbs.seatRole(start, input.Account, args); err != nil {
		return SeatPlan{}, err
	}
	launch, recipe, err := verbs.plan(input)
	if err != nil {
		return SeatPlan{}, err
	}
	own := launch.Args
	if start.Engine == pfmengine.Codex {
		own = codexSeatArgs(own, args)
	}
	if launch.Model != "" {
		own = append(own, "--model", launch.Model)
	}
	switch {
	case launch.Effort == "":
	case start.Engine == pfmengine.Codex:
		own = append(own, action.CodexEffortArg(launch.Effort)...)
	case start.Engine == pfmengine.OMP:
		own = append(own, action.OMPThinkingFlag, launch.Effort)
	default:
		own = append(own, "--effort", launch.Effort)
	}
	verb := leadingWords(start.Engine, args)
	plan.Recipe, plan.Warnings = recipe, launch.Warnings
	plan.Args = slices.Concat(args[:verb], own, args[verb:], prompt)
	for _, entry := range launch.Env {
		if name, _, _ := strings.Cut(entry, "="); !slices.Contains(given, name) {
			plan.Env = append(plan.Env, entry)
		}
	}
	plan.Env = append(plan.Env, envEntries(verbs.Env, given)...)
	return plan, nil
}

// seatAccount is the account start runs on: the one owning the home crosschat gave it, the engine's own home
// where it gave none, else the primary; 0 for a home of no account, or an engine without one.
func (verbs Verbs) seatAccount(start SeatStart) int {
	machine, home := verbs.Runtime.Config, verbs.Runtime.Paths.Home
	account := 0
	switch start.Engine {
	case pfmengine.Claude:
		account = machine.AccountOwningConfigDir(cmp.Or(start.home, claudelaunch.ClaudeStore(home)))
	case pfmengine.Codex:
		account = machine.CodexAccountOwningHome(cmp.Or(start.home, paths.CodexHome(home)))
	case pfmengine.OMP:
		account = machine.OMPAccountOwningHome(start.home)
	}
	if account == 0 && start.home == "" {
		account = machine.PrimaryAccountFor(start.Engine, start.Primary)
	}
	return account
}

// seatRole takes `--agent NAME` out of args and gives its role as the chat's prompt channel. Where pfm composes no
// role, on OpenCode and on a Claude account without the fleet prompt, the flag stays the engine's own (PlanSeat
// refuses it for omp).
func (verbs Verbs) seatRole(start SeatStart, account int, args []string) (rest []string, channel string, err error) {
	policy := verbs.Runtime.Config.EffectiveClaude(account).SystemPrompt
	if agentrole.ValidateSeatPromptPolicy(start.Engine, policy) != nil {
		return args, "", nil
	}
	rest, role := takeFlag(args, "--agent")
	if role == "" {
		return args, "", nil
	}
	values := verbs.Runtime.Paths
	body, constitution, err := agentrole.ResolveSeatPrompt(start.Engine, role, start.Directory, values.Home, "")
	if err != nil {
		return nil, "", err
	}
	if start.Engine == pfmengine.Codex {
		return rest, constitution, nil
	}
	// By its session, so each start of the chat writes the one file again.
	path, err := agentrole.SeatPromptPath(values.SIDDir, start.Session, "")
	if err != nil {
		return nil, "", err
	}
	return rest, path, agentrole.WriteSeatPrompt(values.SIDDir, start.Session, "", body)
}

// crosschatGiven is the names in envCrosschatGiven.
func crosschatGiven(env paths.Env) []string {
	return strings.FieldsFunc(env.Get(envCrosschatGiven), func(r rune) bool { return r == ',' })
}

// envEntries is each variable of names that env sets, as K=V.
func envEntries(env paths.Env, names []string) []string {
	var set []string
	for _, name := range names {
		if value, found := env.Lookup(name); found {
			set = append(set, name+"="+value)
		}
	}
	return set
}
