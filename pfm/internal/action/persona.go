package action

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// openCodeLaunch is one OpenCode seat before its command line and recipe are rendered.
type openCodeLaunch struct {
	// ID is the session a resume continues; empty starts a fresh one.
	ID, CWD, Prompt, Home string
	Machine               pfmconfig.Config
	Persona               workbench.Persona
	// Plugin is the staged seat plugin a persona, model, effort or prompt channel needs.
	Plugin string
	// HerdrPlugin is the staged Herdr reporter every launch loads, persona or not; empty loads none.
	HerdrPlugin string
	// FleetPrompt is the composed fleet prompt a persona launch removes, empty when no clone is recorded.
	FleetPrompt string
	// PromptChannel is launch policy text, never the initial user prompt.
	PromptChannel string
}

// applyWorkbench prepares the persona and the plugins before the launch is rendered, and returns what the
// launch dropped of it (LaunchPersona, PersonaMirror): the chat opens anyway.
func (launch *openCodeLaunch) applyWorkbench(mode workbench.Mode) ([]string, error) {
	persona, warnings, err := LaunchPersona(launch.CWD, launch.Home, pfmengine.OpenCode, mode)
	if err != nil {
		return nil, err
	}
	launch.Persona = persona
	// The Herdr reporter is optional: a staging failure is logged and the
	// chat launches without it, never fails.
	path := paths.OpenCodeHerdrPlugin(launch.Home)
	if err := workbench.StageOpenCodeHerdrPlugin(
		path,
		filepath.Join(launch.Home, ".local", "bin", "pfm"),
	); err != nil {
		obs.Logger(context.Background()).Error(
			"OpenCode chat launches without the Herdr reporter plugin",
			"path", path, obs.FieldErr, err,
		)
	} else {
		launch.HerdrPlugin = path
	}
	if !persona.Applies() {
		return warnings, nil
	}
	warnings = append(warnings, PersonaMirror(persona, pfmengine.OpenCode, launch.Home, nil)...)
	if err := launch.attachSeatPlugin(); err != nil {
		return nil, err
	}
	fleet, err := paths.GeneratedHarnessPrompt(launch.Home, pfmengine.OpenCode)
	if err == nil {
		launch.FleetPrompt = fleet
	} else if !errors.Is(err, paths.ErrNoSourceRepoMarker) && !errors.Is(err, paths.ErrSourceRepoUnusable) {
		wrapped := fmt.Errorf("resolve the fleet prompt an OpenCode workbench launch replaces: %w", err)
		obs.Logger(context.Background()).Error("OpenCode workbench fleet prompt", obs.FieldErr, wrapped)
		return nil, wrapped
	}
	return warnings, nil
}

// LaunchPersona is every launch door's workbench persona read. A persona that
// cannot resolve never refuses the launch: an unknown effort word launches the
// persona on the engine's default effort, any other fault launches without the
// persona, each named in the returned warnings after the settings file's own
// (workbench.Persona.Warnings); the settings envs ride every outcome. A
// workbench that does not enable the engine, or an engine that takes no
// persona, stays the refusal of a new launch, naming its fix.
func LaunchPersona(cwd, home string, engine pfmengine.ID, mode workbench.Mode) (workbench.Persona, []string, error) {
	raw, err := workbench.ForLaunch(cwd, home, engine, mode)
	if err == nil {
		persona, effortErr := personaEffort(raw, engine)
		if effortErr == nil {
			return persona, persona.Warnings, nil
		}
		raw.Effort = ""
		return raw, append(raw.Warnings, effortErr.Error()+"; launching the persona on the default effort"), nil
	}
	if errors.Is(err, workbench.ErrNoPersona) {
		return workbench.Persona{}, nil, err
	}
	if bench, found, benchErr := workbench.Nearest(cwd); benchErr == nil && found && bench.Err == nil &&
		!bench.Enables(engine) {
		return workbench.Persona{}, nil, err
	}
	return workbench.Persona{Envs: raw.Envs, ClaudeSettings: raw.ClaudeSettings}, append(raw.Warnings,
		"workbench persona not applied ("+err.Error()+"); launching without it",
	), nil
}

// PersonaMirror builds the persona's engine mirror before a launch. A build
// that fails launches on the mirror as it stands, named in the returned warning.
// engineSync runs the engine-sync child; nil is the real process table.
func PersonaMirror(persona workbench.Persona, engine pfmengine.ID, home string, engineSync deps.Runner) []string {
	if !persona.Applies() {
		return nil
	}
	if err := workbench.EnsureMirror(persona.Bench, engine, home, engineSync); err != nil {
		return []string{err.Error() + "; launching on the mirror as it stands"}
	}
	return nil
}

// personaEffort is persona with its effort word validated through engine's
// one effort roster and carried lower-cased.
func personaEffort(persona workbench.Persona, engine pfmengine.ID) (workbench.Persona, error) {
	var err error
	switch engine {
	case pfmengine.Claude:
		persona.Effort, err = ClaudeEffort(persona.Effort)
	case pfmengine.Codex:
		persona.Effort, err = CodexEffort(persona.Effort)
	case pfmengine.OpenCode:
		persona.Effort, err = OpenCodeEffort(persona.Effort)
	}
	if err != nil {
		wrapped := fmt.Errorf("workbench %s: %w", persona.Bench.Dir, err)
		obs.Logger(context.Background()).Error("workbench effort", "path", persona.Bench.Dir, obs.FieldErr, wrapped)
		return workbench.Persona{}, wrapped
	}
	return persona, nil
}

func (launch *openCodeLaunch) attachSeatPlugin() error {
	path := paths.OpenCodeWorkbenchPlugin(launch.Home)
	if err := workbench.StageOpenCodeSeatPlugin(path); err != nil {
		return err
	}
	launch.Plugin = path
	return nil
}

// assignments is the environment an OpenCode launch adds: the plugin list of OPENCODE_CONFIG_CONTENT — the
// workbench seat plugin for a persona, the Herdr reporter plugin for every chat — and, for a persona, its
// system and fleet prompt files, all behind the adopter settings' envs (claudelaunch.WithEnvs).
func (launch openCodeLaunch) assignments() ([]string, error) {
	hasPersona := launch.Persona.Prompt != ""
	pluginLog := LaunchPluginLogEnv(launch.Machine, launch.Persona.Envs)
	var plugins []string
	if launch.Plugin != "" {
		plugins = append(plugins, (&url.URL{Scheme: "file", Path: launch.Plugin}).String())
	}
	if launch.HerdrPlugin != "" {
		plugins = append(plugins, (&url.URL{Scheme: "file", Path: launch.HerdrPlugin}).String())
	}
	effort, err := OpenCodeEffort(launch.Persona.Effort)
	if err != nil {
		return nil, err
	}
	model := launch.Persona.Model
	if model != "" {
		provider, name, found := strings.Cut(model, "/")
		if !found || provider == "" || name == "" || hasNUL(model) {
			return nil, fmt.Errorf("OpenCode model %q must be provider/model", model)
		}
	}
	if len(plugins) == 0 && model == "" && effort == "" && launch.PromptChannel == "" {
		return claudelaunch.WithEnvs(launch.Persona.Envs, pluginLog), nil
	}
	if (model != "" || effort != "" || launch.PromptChannel != "") && launch.Plugin == "" {
		return nil, errors.New("OpenCode model, effort and prompt channel require the native seat plugin")
	}
	config := map[string]any{"plugin": plugins}
	if hasPersona {
		config["instructions"] = []string{launch.Persona.Prompt}
	}
	body, err := json.Marshal(config)
	if err != nil {
		obs.Logger(context.Background()).Error("OpenCode launch config", obs.FieldErr, err)
		return nil, err
	}
	env := append(slices.Clone(pluginLog), "OPENCODE_CONFIG_CONTENT="+string(body))
	for _, pair := range [][2]string{
		{openCodeModelEnv, model},
		{openCodeVariantEnv, effort},
		{openCodePolicyEnv, launch.PromptChannel},
	} {
		if pair[1] != "" {
			env = append(env, pair[0]+"="+pair[1])
		}
	}
	if !hasPersona {
		return claudelaunch.WithEnvs(launch.Persona.Envs, env), nil
	}
	if launch.FleetPrompt != "" {
		env = append(env, "PFM_OPENCODE_FLEET_FILE="+launch.FleetPrompt)
	}
	env = append(env, "PFM_OPENCODE_SYSTEM_FILE="+launch.Persona.Prompt)
	return claudelaunch.WithEnvs(launch.Persona.Envs, env), nil
}

// render is the launch as a shell command and as the recipe it is typed from.
func (launch openCodeLaunch) render() (string, *fleetdb.SeatRun, error) {
	assignments, err := launch.assignments()
	if err != nil {
		return "", nil, err
	}
	var words strings.Builder
	args := []string{}
	add := func(flag, value string) {
		if flag != "" {
			args = append(args, flag)
			words.WriteString(" " + flag)
		}
		args = append(args, value)
		words.WriteString(" " + cmdparse.Quote(value))
	}
	if launch.ID != "" {
		add("--session", launch.ID)
	}
	add("", launch.CWD)
	if launch.Prompt != "" {
		add("--prompt", launch.Prompt)
	}
	strip := openCodeStripNames(launch.Machine)
	fallback := pfmengine.MustLookup(pfmengine.OpenCode).Binary
	var command strings.Builder
	if launch.ID != "" {
		command.WriteString(opencodeContinuityBanner(launch.ID))
	}
	command.WriteString(envStripWords(strip))
	writeAssignments(&command, assignments)
	command.WriteByte(' ')
	command.WriteString(binaryWord(
		launch.Machine.OpenCode.Binary, fallback, launch.Machine.Source("opencode.binary") == pfmconfig.SourceFile,
	))
	command.WriteString(words.String())
	recipe := claudelaunch.Launch{Env: assignments, Unset: strip}
	return command.String(), new(fleetdb.SeatRun{
		Binary: binaryWord(launch.Machine.OpenCode.Binary, fallback, false),
		Args:   args,
		CWD:    launch.CWD,
	}.WithEnvDelta(recipe.Recipe(os.Environ()))), nil
}
