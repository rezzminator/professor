package reload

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
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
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
	// keptArgs are the saved recipe's (claudelaunch.KeptChoices).
	keptArgs []string
}

// RestoredSeatRun is the recipe a dead native seat relaunches with, rendered
// from the current config as a reload renders it (renderSeatRun): of old, the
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
	if fresh && engine != pfmengine.Claude {
		request.SessionID = "" // neither engine starts a session under a given id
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
// from its saved recipe and from now, the tier it runs on: the one list a
// reload and every restore keep. A choice the request makes wins, then a tier
// the person switched to in the chat, then the current workbench's, then the
// saved one; a role's prompt file alone stands before the workbench's.
func keepChoices(request Request, old fleetdb.SeatRun, now seatTier, stderr io.Writer) Request {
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
	return request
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
	request = keepChoices(request, old, now, stderr)
	run, err := nativeReloadRun(request, seat.SeatID, stderr)
	if err != nil {
		return request, run, fmt.Errorf("render native seat recipe: %w", err)
	}
	run.Binary, err = nativeReloadBinary(request, old, run.Binary)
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
