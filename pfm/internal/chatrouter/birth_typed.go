package chatrouter

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// TypedRequest is a chat a person starts by typing its engine at a terminal, its launch line rendered by that
// engine's launcher (hookentry).
type TypedRequest struct {
	Terminal  Terminal
	Recipe    SeatRecipe // less Env, Terminal and Space, which Typed knows
	Directory string
	Home      string   // the engine home the chat is recorded under, "" for the engine's own
	Env       []string // K=V
	Args      []string // the engine arguments pfm adds, kept for every later start
	Words     []string // the person's own, of this start alone
	// New is a chat whose words resume nothing: it takes the space it is started from. Session is the
	// conversation the words resume, "" when they name none.
	New     bool
	Session string
	Focus   bool // show the new tab of a chat that cannot run in the terminal it was typed in
	// Detached is a chat typed with no terminal to show it in: it runs in its tmux server alone.
	Detached bool
}

// Command is the program this process becomes, in Env.
type Command struct{ Argv, Env []string }

// Typed is the start of a typed chat. One that shows in the terminal it was typed in, itself in its own Herdr
// pane or as a client of its tmux server, is the Command this process becomes, so the shell keeps its signals and
// its exit code; one with no such terminal is started here, in a tab or a server of its own, and has no Command.
func (verbs Verbs) Typed(ctx context.Context, request TypedRequest) (*Command, error) {
	choice := &request.Terminal.Choice
	label := ""
	if request.New {
		space, workspace, err := verbs.birthSpace(ctx, choice, request.Directory, "")
		if err != nil {
			fmt.Fprintf(verbs.Warnings, "pfm: %v\n", err)
		}
		request.Recipe.Space, label = space, workspace
	} else if choice.Backend == spawn.BackendHerdr && !choice.InPlace && choice.Places != nil {
		places, err := choice.Places(ctx)
		if err != nil {
			return nil, fmt.Errorf("place the chat: %w", err)
		}
		label = places.Of(request.Directory, request.Session).Label
	}
	request.Recipe.Terminal = choice.Backend
	launch := Launch{Home: request.Home}
	launch.Args, launch.Model, launch.Effort = splitOwnArgs(request.Args)
	var err error
	if launch.Env, err = request.Recipe.environ(request.Env); err != nil {
		return nil, err
	}
	if launch.Bin, err = writeSeatLauncher(verbs.Runtime.Paths, verbs.Runtime.Config); err != nil {
		return nil, err
	}
	flags := launch.flags()
	flags["engine"], flags["directory"] = engineName(request.Recipe.Engine), request.Directory
	if request.Recipe.Name != "" {
		flags["name"] = request.Recipe.Name
	}
	if len(request.Words) > 0 {
		flags["first"] = request.Words
	}
	here := choice.InPlace || choice.Backend == spawn.BackendTmux && !request.Detached
	if choice.InPlace {
		flags["here"] = true
	} else {
		flags["terminal"] = choice.Backend
	}
	if !here {
		flags[flagJSON] = true
		if label != "" {
			flags["space"] = label
		}
		if request.Focus {
			flags["attach"] = true
		}
		answer, err := verbs.start(
			ctx,
			NewRequest{Terminal: request.Terminal},
			launchRequest(flagNew, flags, nil, launch.Args),
		)
		if err != nil {
			return nil, err
		}
		if answer.Exit != 0 {
			return nil, errors.New(cmp.Or(failureLine(answer.Text), "crosschat started no chat"))
		}
		return nil, nil
	}
	if !choice.InPlace {
		flags["attach"] = true
	}
	router, err := verbs.routerAt(request.Terminal)
	if err != nil {
		return nil, err
	}
	argv, environ, err := router.becomes(flags, nil, launch)
	if err != nil {
		return nil, err
	}
	if environ == nil {
		environ = os.Environ()
	}
	return &Command{Argv: argv, Env: paths.ApplyEnv(environ, nil, launch.Env)}, nil
}

// newInPlace is New in the caller's own Herdr pane: the command that becomes the chat there, for the caller to run.
func (verbs Verbs) newInPlace(
	ctx context.Context, request NewRequest, born Born, flags map[string]any,
) (Born, error) {
	router, err := verbs.routerAt(request.Terminal)
	if err != nil {
		return born, err
	}
	var words []string
	if request.Prompt != "" {
		words = []string{request.Prompt}
		if strings.HasPrefix(request.Prompt, "--") { // crosschat would read it as a flag
			words[0] = " " + request.Prompt
		}
	}
	choice := request.Terminal.Choice
	flags["here"] = true
	if born.Run, _, err = router.becomes(flags, words, born.Launch); err != nil {
		return born, err
	}
	born.Dir, born.Env = request.Directory, slices.Concat(router.Env, born.Launch.Env)
	born.Seat = chat.CallTarget{Backend: choice.Backend, SocketPath: choice.HerdrSocket, Pane: choice.HerdrPane}
	verbs.recordSpawn(ctx, request, born, cmp.Or(request.Clock, clock.Real).Now())
	return born, nil
}

// becomes is the `crosschat new` a process of the caller's own terminal turns into, and its environment as command
// gives it, launch's still to be laid over it: each variable is named alone, so its value stays out of every
// process list.
func (router Router) becomes(flags map[string]any, words []string, launch Launch) (argv, environ []string, err error) {
	names := make([]string, len(launch.Env))
	for index, entry := range launch.Env {
		names[index], _, _ = strings.Cut(entry, "=")
	}
	flags[flagEnv] = names
	return router.command(launchRequest(flagNew, flags, words, launch.Args).Argv()...)
}
