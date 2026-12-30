// Package seatrecipe renders the recipe a native Herdr seat starts its engine from.
//
// seatrecipe.go: a seat's recipe rendered from the current config for every restore, and the one list of what it
// keeps of the saved one.
// seat_tier.go: the model and effort the person switched to in the chat.
// recipe_account.go: the account a recipe's environment names.
// remote_control.go: a saved recipe under today's Remote Control policy.
package seatrecipe

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/agentrole"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// seatChoices is what a native seat's relaunch adds to its Request: the
// workbench's own words and what the saved recipe keeps.
type seatChoices struct {
	// configDir is the config dir of a Claude chat on a machine with no roster.
	configDir string
	// personaPrompt is the workbench's prompt, as PromptChannel carries one.
	personaPrompt string
	// modelFromPersona and effortFromPersona say the workbench named that tier,
	// not the person asking for this launch.
	modelFromPersona, effortFromPersona bool
	// keptArgs are the saved recipe's (claudelaunch.KeptChoices, action.OMPKeptChoices).
	keptArgs []string
	// ompCache1H is the cache choice of an omp chat's saved recipe, nil for none.
	ompCache1H *bool
}

// Request is one native seat's relaunch as the recipe is rendered from it.
type Request struct {
	Engine    pfmengine.ID
	SessionID string
	CWD       string
	Account   int
	Cache1H   bool
	// Name is the chat's pfm label, carried to Claude as --name; "" carries nothing.
	Name string
	// Model and Effort pin the seat's tier; "" inherits what the CLI would choose.
	Model  string
	Effort string
	// PromptChannel is composed for the engine: a system-prompt file path for Claude, the developer
	// instructions value for Codex.
	PromptChannel  string
	Envs           map[string]string // the adopter settings' envs (workbench.Persona.Envs)
	ClaudeSettings map[string]any    // the adopter settings' claude.settings (workbench.Persona.ClaudeSettings)
	// Home and Machine are the Claude launch's whole policy, read by action.ClaudeSpawn.
	Home    string
	Machine pfmconfig.Config
	fresh   bool
	seatChoices
}

// RestoredSeatRun is the recipe a dead native seat relaunches with, rendered
// from the current config (renderSeatRun): of old, the
// seat's saved recipe, it keeps the account, the cache, the directory and the
// person's own choices (keepChoices), nothing else, and it never has more
// permission than old had. fresh starts the
// chat anew under its own session id instead of resuming it. It fails rather
// than guess an account, and never answers old itself.
func RestoredSeatRun(
	ctx context.Context,
	runtime pfmconfig.Runtime,
	seat fleetdb.Seat,
	old fleetdb.SeatRun,
	fresh bool,
	stderr io.Writer,
) (fleetdb.SeatRun, error) {
	engine := pfmengine.ID(seat.Engine)
	if _, err := pfmengine.Lookup(engine); err != nil {
		return fleetdb.SeatRun{}, err
	}
	machine := runtime.Config
	request := Request{
		Engine: engine, SessionID: seat.SessionID, Name: seat.Name, CWD: old.CWD,
		Home: runtime.Paths.Home, Machine: machine, fresh: fresh,
	}
	if fresh && engine != pfmengine.Claude && engine != pfmengine.OMP {
		request.SessionID = "" // neither other engine starts a session under a given id
	}
	switch {
	case engine == pfmengine.OpenCode:
		request.Account = machine.PrimaryOpenCodeAccount()
	case engine == pfmengine.Claude && len(machine.Accounts) == 0:
		request.configDir = claudelaunch.ConfigDirFromEnv(old.Env)
	default:
		account, found := RecipeAccount(machine, engine, old.Env)
		if !found {
			name := pfmengine.MustLookup(engine).LongName
			directory := recipeDirectory(engine, old.Env)
			if directory == "" {
				return fleetdb.SeatRun{}, fmt.Errorf("its saved launch names no %s account directory", name)
			}
			return fleetdb.SeatRun{}, fmt.Errorf(
				"its saved launch runs on %s, which no single configured %s account owns", directory, name)
		}
		request.Account = account
	}
	if engine == pfmengine.Claude {
		request.Cache1H = machine.EffectiveClaude(request.Account).Cache1H
		if recorded, _, valid := recipeCache(old.Env); valid {
			request.Cache1H = recorded
		}
	}
	persona, warnings, err := action.LaunchPersona(request.CWD, request.Home, engine, workbench.Resume)
	if err != nil {
		return fleetdb.SeatRun{}, err
	}
	if engine != pfmengine.OpenCode { // its plan reads the persona again and reports it
		if engine == pfmengine.Codex {
			warnings = append(warnings, action.PersonaMirror(persona, engine, request.Home, nil)...)
		}
		launchnotice.Print(stderr, "pfm chat open", warnings)
	}
	request, run, err := renderSeatRun(ctx, runtime, request.withPersona(persona), seat, old, stderr)
	if err != nil {
		return fleetdb.SeatRun{}, err
	}
	switch engine {
	case pfmengine.Claude:
		run.Args = claudelaunch.CapPermissions(old.Args, run.Args)
	case pfmengine.Codex:
		run.Args = action.CapCodexPosture(old.Args, run.Args)
	}
	warning, err := respawnPromptWarning(request)
	if err != nil {
		return fleetdb.SeatRun{}, err
	}
	if warning != "" {
		launchnotice.Print(stderr, "pfm chat open", []string{warning})
	}
	return run, nil
}

// withPersona is request on persona: a tier the request names wins over it.
func (request Request) withPersona(persona workbench.Persona) Request {
	model, effort := persona.ModelOr(request.Model), persona.EffortOr(request.Effort)
	request.modelFromPersona = model != request.Model
	request.effortFromPersona = effort != request.Effort
	request.Model, request.Effort = model, effort
	request.Envs = persona.Envs
	request.ClaudeSettings = persona.ClaudeSettings
	request.personaPrompt = persona.Body
	if request.Engine == pfmengine.Claude {
		request.personaPrompt = persona.Prompt
	}
	return request
}

// keepChoices completes request with what the person chose for the chat, read
// from its saved recipe and from now, the tier it runs on: the one list every
// restore keeps; the error is a restriction of the chat's that cannot be kept. A choice the request makes wins, then a tier
// the person switched to in the chat, then the current workbench's, then the
// saved one; a role's prompt file alone stands before the workbench's.
func keepChoices(request Request, old fleetdb.SeatRun, now seatTier, stderr io.Writer) (Request, error) {
	var model, effort, prompt string
	var dropped []string
	switch request.Engine {
	case pfmengine.Claude:
		kept := claudelaunch.ReadKeptChoices(old.Args, request.Home)
		model, effort, prompt, dropped = kept.Model, kept.Effort, kept.PromptFile, kept.Dropped
		request.keptArgs = kept.Args
	case pfmengine.Codex:
		model, effort, prompt, dropped = action.CodexKeptChoices(old.Args)
	case pfmengine.OpenCode:
		model, effort, prompt = action.OpenCodeKeptChoices(old.Env)
	case pfmengine.OMP:
		var err error
		if model, effort, request.keptArgs, dropped, err = action.OMPKeptChoices(old.Args); err != nil {
			return request, fmt.Errorf("the chat would come back with more permission than it had: %w", err)
		}
		request.ompCache1H = action.OMPCacheIn(old.Env)
	}
	for _, line := range dropped {
		fmt.Fprintf(stderr, "pfm WARN: chat %q: %s\n", request.Name, line)
	}
	switched := now.switchedFrom(request.Engine, seatTier{model: model, effort: effort})
	if request.Model == "" || request.modelFromPersona {
		request.Model = cmp.Or(switched.model, request.Model, model)
	}
	if request.Effort == "" || request.effortFromPersona {
		request.Effort = cmp.Or(switched.effort, request.Effort, effort)
	}
	if request.Engine == pfmengine.Claude && agentrole.IsSeatPromptPath(prompt) {
		request.PromptChannel = cmp.Or(request.PromptChannel, prompt)
	}
	request.PromptChannel = cmp.Or(request.PromptChannel, request.personaPrompt, prompt)
	return request, nil
}

// renderSeatRun renders a native seat's recipe from request and the choices
// old keeps, ready for the seat host: an absolute executable and directory.
func renderSeatRun(
	ctx context.Context,
	runtime pfmconfig.Runtime,
	request Request,
	seat fleetdb.Seat,
	old fleetdb.SeatRun,
	stderr io.Writer,
) (Request, fleetdb.SeatRun, error) {
	if recipeHasNUL(old) {
		return request, fleetdb.SeatRun{}, errors.New("native seat's saved recipe contains NUL")
	}
	now, err := currentTier(ctx, runtime, seat, old.Env)
	if err != nil { // the chat still opens, on the tier it was launched with
		fmt.Fprintf(
			stderr,
			"pfm WARN: chat %q: a model or effort switched in the chat is unknown: %v\n",
			request.Name,
			err,
		)
	}
	if request, err = keepChoices(request, old, now, stderr); err != nil {
		return request, fleetdb.SeatRun{}, err
	}
	run, err := planRun(request, seat.SeatID, stderr)
	if err != nil {
		return request, run, fmt.Errorf("render native seat recipe: %w", err)
	}
	run.Binary, err = launchBinary(request, old, run.Binary)
	if err != nil {
		return request, run, err
	}
	if !filepath.IsAbs(run.Binary) || !filepath.IsAbs(run.CWD) {
		return request, run, fmt.Errorf(
			"native seat recipe binary and cwd must be absolute, got %q in %q", run.Binary, run.CWD)
	}
	if recipeHasNUL(run) {
		return request, run, errors.New("native seat recipe contains NUL")
	}
	return request, run, nil
}

func recipeHasNUL(run fleetdb.SeatRun) bool {
	for _, word := range append(append([]string{run.Binary, run.CWD}, run.Args...), run.Env...) {
		if strings.ContainsRune(word, '\x00') {
			return true
		}
	}
	return false
}

// planRun renders the engine's launch: Claude's own spawn, else the canonical seat plan.
func planRun(request Request, name string, stderr io.Writer) (fleetdb.SeatRun, error) {
	if request.Engine == pfmengine.Claude {
		spawn, err := claudeSpawn(request)
		if err != nil {
			return fleetdb.SeatRun{}, err
		}
		return spawn.SeatRun(request.CWD)
	}
	headless := action.HeadlessRequest{
		Engine: request.Engine, Name: name, CWD: request.CWD, Home: request.Home,
		PrimaryAccount: request.Account, Config: request.Machine, Model: request.Model, Effort: request.Effort,
		PromptChannel: request.PromptChannel, ResumeSessionID: request.SessionID, Envs: request.Envs,
		KeptArgs: request.keptArgs, Cache1H: request.ompCache1H,
	}
	if request.fresh { // under its own id, where its engine takes one
		headless.ResumeSessionID, headless.SessionID = "", request.SessionID
	}
	plan, err := action.PlanSeat(headless)
	if err != nil {
		return fleetdb.SeatRun{}, err
	}
	if plan.SeatRun == nil {
		return fleetdb.SeatRun{}, errors.New("canonical planner returned no native recipe")
	}
	plan.Report(stderr, "pfm chat open")
	return *plan.SeatRun, nil
}

// launchBinary turns a recipe's command word into an executable,
// never the managed launcher, which would recurse into pfm. Claude takes the
// build the launcher picks now, so a relaunch moves the chat onto the newest
// installed Claude Code; Codex, OpenCode and omp, their config naming no
// executable, keep the seat's.
func launchBinary(request Request, old fleetdb.SeatRun, binary string) (string, error) {
	if filepath.IsAbs(binary) {
		return binary, nil
	}
	if request.Engine != pfmengine.Claude {
		if binary == pfmengine.MustLookup(request.Engine).Binary {
			return old.Binary, nil
		}
		return binary, nil
	}
	// A timer or a bare server has a shorter PATH than the shell that opened the
	// chat: the directory the chat last ran claude from is searched last.
	search := paths.OSEnv{}.Get("PATH")
	if filepath.IsAbs(old.Binary) {
		search += string(filepath.ListSeparator) + filepath.Dir(old.Binary)
	}
	resolved, err := gather.ResolveClaudeBinary(request.Home, binary, search)
	if err != nil {
		return "", fmt.Errorf("resolve native relaunch Claude binary: %w", err)
	}
	return resolved, nil
}

// claudeSpawn is request as the one Claude launch builder takes it.
func claudeSpawn(request Request) (action.ClaudeSpawn, error) {
	effort, err := action.ClaudeEffort(request.Effort)
	if err != nil {
		return action.ClaudeSpawn{}, fmt.Errorf("resolve claude relaunch effort: %w", err)
	}
	spawn := action.ClaudeSpawn{
		Purpose:        action.PurposeResume,
		Account:        request.Account,
		Cache1H:        &request.Cache1H,
		Dir:            request.CWD,
		Home:           request.Home,
		Machine:        request.Machine,
		Model:          request.Model,
		Effort:         effort,
		PromptFile:     request.PromptChannel,
		Envs:           request.Envs,
		ClaudeSettings: request.ClaudeSettings,
		Name:           request.Name,
		Args:           request.keptArgs,
		ConfigDir:      request.configDir,
	}
	if request.fresh {
		spawn.Purpose, spawn.SessionID = action.PurposeInteractive, request.SessionID
	} else {
		spawn.Resume = request.SessionID
	}
	return spawn, nil
}

// respawnPromptWarning is why the relaunched Claude chat will start without its system
// prompt file, or "" when it carries what a fresh launch would carry.
func respawnPromptWarning(request Request) (string, error) {
	if request.Engine != pfmengine.Claude {
		return "", nil
	}
	spawn, err := claudeSpawn(request)
	if err != nil {
		return "", err
	}
	return spawn.PromptWarning(), nil
}

// cacheEnvName is the variable a Claude recipe carries its cache choice in.
func cacheEnvName() string {
	for _, knob := range claudelaunch.Knobs() {
		if knob.Name == "cache1h" && knob.Wire == claudelaunch.WireEnv {
			return knob.Target
		}
	}
	return ""
}

// recipeCache is the cache choice a Claude recipe's environment records, and
// the recorded word; valid is false when that word is neither choice.
func recipeCache(env []string) (cache1H bool, word string, valid bool) {
	word = lastEnvValue(env, cacheEnvName())
	return word == "1h", word, word == "1h" || word == "5m"
}

func lastEnvValue(env []string, key string) string {
	for index := len(env) - 1; index >= 0; index-- {
		if value, found := strings.CutPrefix(env[index], key+"="); found {
			return value
		}
	}
	return ""
}
