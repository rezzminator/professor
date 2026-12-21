package main

import (
	"context"
	"io"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/link"
)

// routeChatVerb is runChatWithRuntime's routing ahead of pfm's verb switch: pfm's own link routing
// first, then the chat router (chatrouter.Command.Dispatch); handled false is pfm's own code to run, on rest.
func routeChatVerb(
	ctx context.Context, verb string, args []string, stdin io.Reader, stdout, stderr io.Writer, runtime commandRuntime,
) (int, bool, []string) {
	code, handled, rest := runChatVerbAcrossLink(ctx, verb, args, stdout, stderr, runtime)
	if handled {
		return code, true, rest
	}
	code, handled = chatrouter.Command{
		Runtime: runtime, Runner: commandRunner, Stdin: stdin, Stdout: stdout, Stderr: stderr,
		Launch: chatrouter.LaunchDoors{Dir: runDir, EngineAccount: resolveRunEngineAccount},
		Print:  printChatRows,
		Remote: func(ctx context.Context, all bool, repoName string) []link.Outcome[link.Listing] {
			return listAcrossLinks(ctx, clock.Real, runtime.Config.LinkConfig, all, repoName)
		},
	}.Dispatch(ctx, verb, rest)
	return code, handled, rest
}
