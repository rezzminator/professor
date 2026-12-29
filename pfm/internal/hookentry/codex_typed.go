package hookentry

import (
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// CodexTyped is the shell's cx: a Codex chat in the terminal it is typed in. Words that make Codex open no chat
// run it in place.
func CodexTyped(
	args []string,
	stdout, stderr io.Writer,
	runtime config.Runtime,
	env paths.Env,
	runner deps.Runner,
) int {
	const verb = "pfm internal codex-typed"
	if !pfmengine.CodexOpensScreen(args) {
		return CodexLaunchWith(args, stderr, runtime, runner)
	}
	subcommand, _ := pfmengine.CodexSubcommand(args)
	ctx := launchContext()
	choice, err := chat.BirthBackend(ctx, "shim.cx", runtime.Config.Chat.Backend)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", verb, err)
		return spawn.FailureCode(err)
	}
	directory, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "%s: resolve cwd: %v\n", verb, err)
		return 1
	}
	primary := launchPrimaryAccount(runtime, stderr)
	line, err := codexLaunchLine(args, primary, stderr, runtime, runner)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	home := env.Get("CODEX_HOME")
	if choice.Backend == spawn.BackendHerdr {
		// A Herdr chat runs on the roster's Codex account, as one pfm chat new starts there; any other on the
		// shell's own.
		account := runtime.Config.PrimaryAccountFor(pfmengine.Codex, primary)
		if home, err = runtime.Config.RosterHome(pfmengine.Codex, account); err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", verb, err)
			return 1
		}
		line.env = append(line.env, "CODEX_HOME="+home)
	}
	return startTyped(
		ctx,
		verb,
		chatrouter.NewVerbs(&runtime, obs.Runner(runner), env, stderr),
		chatrouter.TypedRequest{
			Terminal:  chatrouter.FreshTerminal(choice, pfmengine.Codex),
			Recipe:    chatrouter.SeatRecipe{Engine: pfmengine.Codex, Binary: line.binary, Unset: line.unset},
			Directory: directory, Home: home, Env: line.env, Args: line.own, Words: args,
			New: !codexSessionSubcommands[subcommand], Session: codexResumed(args), Focus: true,
		},
		stdout,
		stderr,
	)
}

// codexResumed is the conversation a Codex launch with args resumes by its id, "" for none.
func codexResumed(args []string) string {
	subcommand, _ := pfmengine.CodexSubcommand(args)
	if subcommand != action.CodexResume {
		return ""
	}
	for _, word := range args[slices.Index(args, subcommand)+1:] {
		if pfmengine.IsUUID(word) {
			return word
		}
	}
	return ""
}
