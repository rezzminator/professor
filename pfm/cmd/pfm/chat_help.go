package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/cli"
)

// chatHelp runs only the local parser, with a synthetic --help, never the
// supplied command. Its declarations tell us whether the original help word
// was an option value. No target, config, link or child is needed for either.
func chatHelp(family string, args []string, stdout, stderr io.Writer) (int, bool) {
	headless := family == headlessCommand
	if len(args) == 0 && !headless {
		chatrouter.PrintChatUsage(stderr)
		return 2, true
	}
	prefix := len(args) > 0 && args[0] == helpCommand
	if prefix {
		args = args[1:]
	}
	if len(args) == 0 || cli.IsHelpFlag(args[0]) {
		if !headless {
			chatrouter.PrintChatUsage(stdout)
			return 0, true
		}
		fmt.Fprintln(stdout, "usage: pfm headless [exec] [options] [-- ENGINE_ARGS...]")
		fmt.Fprintln(stdout, "  exec runs an engine process; run starts a live chat (pfm chat new).")
		fmt.Fprintln(stdout, "  transcript = pfm chat read; other chat commands: pfm chat --help")
		args, prefix = []string{execVerb}, true
	}
	verb, rest := args[0], args[1:]
	if headless {
		verb = headlessVerb(verb)
		if strings.HasPrefix(verb, "-") {
			verb, rest = execVerb, args
		}
	}
	probe := []string{helpFlag}
	if verb == "schedule" {
		if len(rest) > 0 && rest[0] == helpCommand {
			rest, prefix = rest[1:], true
		}
		if len(rest) > 0 && !cli.IsHelpFlag(rest[0]) {
			probe, rest = []string{rest[0], helpFlag}, rest[1:]
		}
	}
	if !prefix && !slices.ContainsFunc(rest, cli.IsHelpFlag) {
		return 0, false
	}
	var usage cli.Help
	var code int
	if headless && verb == execVerb {
		code = runHeadlessExec(probe, nil, &usage, &usage, commandRuntime{})
		if !prefix {
			rest, _, _ = cli.ExpandHeadlessFileArgs(usage.Flags, rest)
		}
	} else {
		code = dispatchChat(verb, probe, nil, &usage, &usage, commandRuntime{}, context.Background())
	}
	if !prefix && !chatrouter.WantsHelp(verb, rest, usage.Flags) {
		return 0, false
	}
	if code != 0 {
		_, _ = usage.WriteTo(stderr)
		return code, true
	}
	_, _ = usage.WriteTo(stdout)
	switch verb {
	case callVerb, askAction, newAction, nameFlag, branchAction:
		fmt.Fprintln(stdout, "Use -- before literal arguments, including a final -h or --help.")
	}
	return 0, true
}
