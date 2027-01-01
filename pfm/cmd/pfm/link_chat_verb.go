package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
)

// chatLinkValuedFlags are, per verb that crosses a link, the flags taking a value: that value is
// never the chat target.
var chatLinkValuedFlags = map[string][]string{
	"last": nil, "capture": nil, "status": nil, readVerb: {"tail"}, killVerb: nil,
	callVerb:  {"then", fileFlag, toFlag},
	askAction: {timeoutFlag, "settle"},
	newAction: {
		nameFlag, engineFlag, "backend", "cwd", "account", "cache", modelFlag, "effort", "prompt-file", "agent-role",
		"harness-prompt", timeoutFlag, "settle",
	},
}

// The chat verb and flags the address door names apart from the verbs' own flag sets.
const (
	callVerb    = "call"
	killVerb    = "kill"
	readVerb    = "read"
	toFlag      = "to"
	fileFlag    = "file"
	nameFlag    = "name"
	timeoutFlag = "timeout"
	engineFlag  = "engine"
	modelFlag   = "model"
)

// runChatVerbAcrossLink is the door last, capture, status, read, call, ask, new and kill open with: a verb whose
// target (the first argument that is no flag nor a flag's value; for new its --name wherever it stands, else
// that first argument) is {link}:{chat} runs on that machine with its arguments as given, the target now
// naming the chat there, and for any other target is left to the verb. A call's --to and --file name
// this machine's chats and files, so a call carrying either stays here or is refused. A verb left here
// gets back args with a target naming this machine ({self}:{chat}) cut to the chat.
func runChatVerbAcrossLink(
	ctx context.Context, verb string, args []string, stdout, stderr io.Writer, runtime commandRuntime,
) (int, bool, []string) {
	valued, crosses := chatLinkValuedFlags[verb]
	if !crosses {
		return 0, false, args
	}
	at, named, prefix, file := -1, -1, "", false
	for i := 0; i < len(args); i++ {
		// Once the message or prompt begins, its words cannot select a
		// different machine, even if they look like --name, --to or --file.
		if at >= 0 && (verb == callVerb || verb == askAction) {
			file = file || (verb == callVerb && args[i] == "--"+fileFlag)
			break
		}
		isFlag := len(args[i]) > 1 && args[i][0] == '-' && args[i] != "--"
		name, _, hasValue := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		switch {
		case args[i] == "--":
			if at < 0 && i+1 < len(args) {
				at = i + 1
			}
			i = len(args)
		case !isFlag:
			if verb == newAction && (named >= 0 || at >= 0) {
				i = len(args)
			} else if at < 0 {
				at = i
			}
		case name == toFlag && verb == callVerb:
			return 0, false, args
		case verb == newAction && name == nameFlag && hasValue:
			named, prefix = i, args[i][:strings.Index(args[i], "=")+1]
		case slices.Contains(valued, name) && !hasValue:
			i++
			if name == nameFlag && i < len(args) {
				named, prefix = i, ""
			}
		}
		file = file || (isFlag && name == fileFlag && verb == callVerb)
	}
	if named >= 0 {
		at = named
	} else {
		prefix = ""
	}
	if at < 0 {
		return 0, false, args
	}
	target := strings.TrimPrefix(args[at], prefix)
	address, code, ok := resolveChatTarget(verb, target, stderr, []commandRuntime{runtime})
	if !ok {
		return code, true, nil
	}
	if !address.IsRemote() {
		local := slices.Clone(args)
		local[at] = prefix + address.Chat
		return 0, false, local
	}
	if file {
		fmt.Fprintf(stderr, "pfm chat call: --file names a file on this machine and does not cross a link; "+
			"pass the message text\n")
		return 2, true, nil
	}
	remote := slices.Clone(args)
	remote[at] = prefix + address.Chat
	return runRemoteChat(ctx, verb, address, remote, stdout, stderr, []commandRuntime{runtime}), true, nil
}
