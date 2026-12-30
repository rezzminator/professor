// seat_recipe.go: SeatRecipe, what a new chat's launcher is handed, and the launcher program itself.

package chatrouter

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// EnvSeatRecipe carries a SeatRecipe to pfm's launcher in the new chat's terminal.
const EnvSeatRecipe = "PFM_SEAT_RECIPE"

// SeatRecipe is what pfm's launcher (`pfm internal seat-engine`), which crosschat starts as the chat's engine
// at every start and reload, needs beside the arguments and environment crosschat gives it.
type SeatRecipe struct {
	Engine     pfmengine.ID `json:"engine"`
	Binary     string       `json:"binary"`
	Name       string       `json:"name,omitempty"`
	Automatic  bool         `json:"automatic,omitempty"`
	Terminal   string       `json:"terminal"`
	CostLedger bool         `json:"cost_ledger,omitempty"`
	Env        []string     `json:"env,omitempty"`   // the names of Launch.Env, whose values a reload may change
	Unset      []string     `json:"unset,omitempty"` // the names the engine must not inherit
	Parent     string       `json:"parent,omitempty"`
	BranchOf   string       `json:"branch_of,omitempty"`
	Space      string       `json:"space,omitempty"`
	// Real is a Claude Binary that is Claude Code itself, not a name pfm's Claude launcher answers to: in tmux
	// the launcher is put before it.
	Real bool `json:"real,omitempty"`
	// Tied ends a tmux chat with the terminal it was typed in.
	Tied bool `json:"tied,omitempty"`
	// Waiter is the launcher waiting for a tmux chat typed with no terminal, nil for none.
	Waiter *SeatWaiter `json:"waiter,omitempty"`
}

// EnvNames are the variables of env the engine is started with: the recipe's, and an omp chat's cache choice
// crosschat was given since by a reload, which the recipe of a chat started without one does not name.
func (recipe SeatRecipe) EnvNames(env paths.Env) []string {
	names := slices.Clone(recipe.Env)
	if recipe.Engine == pfmengine.OMP && !slices.Contains(names, action.EnvOMPCache) &&
		slices.Contains(crosschatGiven(env), action.EnvOMPCache) {
		names = append(names, action.EnvOMPCache)
	}
	return names
}

// SeatWaiter is how a chat's launcher and its engine meet: the engine starts at tmux's Start channel, writes its
// exit status to the file Status and signals the Done channel.
type SeatWaiter struct {
	Start  string `json:"start"`
	Done   string `json:"done"`
	Status string `json:"status"`
}

// environ is env with recipe, naming env's variables, for the chat's launcher.
func (recipe SeatRecipe) environ(env []string) ([]string, error) {
	recipe.Env = nil
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		recipe.Env = append(recipe.Env, name)
	}
	raw, err := json.Marshal(recipe)
	if err != nil {
		return nil, fmt.Errorf("encode the seat recipe: %w", err)
	}
	return append(slices.Clone(env), EnvSeatRecipe+"="+string(raw)), nil
}

// writeSeatLauncher writes the one program crosschat can start as an engine: it runs this pfm's seat-engine on
// the arguments it is given. It is written at every launch, so it always names the pfm that launched last.
func writeSeatLauncher(values paths.Values, machine pfmconfig.Config) (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find this pfm for the seat launcher: %w", err)
	}
	path := values.SeatLauncher()
	if err := atomicfile.Write(path, launcherScript("", executable, machine, ""), 0o700); err != nil {
		return "", fmt.Errorf("write the seat launcher: %w", err)
	}
	return path, nil
}

// launcherScript runs, after the line before, seat-engine of the pfm at executable on words and the arguments the
// script is given.
func launcherScript(before, executable string, machine pfmconfig.Config, words string) []byte {
	line := "exec " + cmdparse.Quote(executable)
	if machine.Path != "" {
		line += " --config " + cmdparse.Quote(machine.Path)
	}
	line += " internal seat-engine " + words + `"$@"`
	// In tmux the engine starts through the person's zsh, whose .zshenv it then has, as in any tmux window.
	return []byte(
		"#!/bin/sh\n" + before + "case \"${TMUX_PANE:+${SHELL##*/}}\" in\nzsh) exec \"$SHELL\" -c " + cmdparse.Quote(
			line,
		) +
			" seat-engine \"$@\" ;;\nesac\n" + line + "\n",
	)
}

// EngineFlag, before the engine's arguments, makes the launcher plan the chat itself (Verbs.PlanSeat): crosschat
// started it by its own settings, with no recipe of pfm's.
const EngineFlag = "--engine"

// EngineLauncher is the launcher crosschat's settings name for engine: it runs the pfm at executable. A chat keeps
// it for life, so on a machine pfm has left it is the plain engine.
func EngineLauncher(executable string, machine pfmconfig.Config, engine pfmengine.ID) []byte {
	plain := "[ -x " + cmdparse.Quote(executable) + " ] || exec " + pfmengine.MustLookup(engine).Binary + ` "$@"` + "\n"
	return launcherScript(plain, executable, machine, EngineFlag+" "+engineName(engine)+" ")
}

// ErrNoRecipe is a seat launcher started without the recipe pfm hands it.
var ErrNoRecipe = errors.New(EnvSeatRecipe + " names no engine")

// DecodeSeatRecipe is the recipe of the launcher's environment.
func DecodeSeatRecipe(raw string) (SeatRecipe, error) {
	var recipe SeatRecipe
	if raw == "" {
		return recipe, ErrNoRecipe
	}
	if err := json.Unmarshal([]byte(raw), &recipe); err != nil {
		return recipe, fmt.Errorf("read %s: %w", EnvSeatRecipe, err)
	}
	if recipe.Engine == "" || recipe.Binary == "" {
		return recipe, ErrNoRecipe
	}
	return recipe, nil
}
