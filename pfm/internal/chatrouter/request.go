package chatrouter

import (
	"fmt"
	"slices"
	"strings"
)

// crosschat's argument keys more than one verb uses; each is a flag of its command line but keyArgs.
const (
	keyArgs     = "args" // the positional words, in the command line's order
	keyChat     = "chat"
	keyModel    = "model"
	flagJSON    = "json"
	flagEffort  = "effort"
	flagEnv     = "env"
	flagHide    = "hide"
	flagNew     = "new"
	keyKilled   = "killed"   // the end reason of a killed chat, and the ls flag that lists them
	keyUncapped = "uncapped" // the ls flag that lifts the cap on ended and killed chats
	keySession  = "session"  // the ls flag, repeatable, that keeps the chats of these session ids
	// flagReplyVia is read off the command line before a verb parses it, so it travels among the words.
	flagReplyVia = "reply-via"
)

// Request is one crosschat verb: the tool is the verb, Args its flags (the command line's spelling: a
// switch true, a value a string, a repeatable flag a list) and its positional words under "args".
type Request struct {
	Tool string
	Args map[string]any
}

// newRequest is tool with flags and positional words. Words that start with "--" are fenced off, so
// crosschat reads them as text and never as its own flags.
func newRequest(tool string, flags map[string]any, words ...string) Request {
	args := map[string]any{}
	for name, value := range flags {
		args[name] = value
	}
	if len(words) > 0 {
		if slices.ContainsFunc(words, func(word string) bool { return word == "-h" || strings.HasPrefix(word, "--") }) {
			words = append([]string{"--"}, words...)
		}
		if via, crossed := args[flagReplyVia].(string); crossed {
			delete(args, flagReplyVia)
			words = append([]string{"--" + flagReplyVia, via}, words...)
		}
		args[keyArgs] = words
	}
	return Request{Tool: tool, Args: args}
}

// Argv is the request as crosschat's command line: the verb, each flag (sorted), then the positional
// words.
func (request Request) Argv() []string {
	names := make([]string, 0, len(request.Args))
	for name := range request.Args {
		if name != keyArgs {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	argv := []string{request.Tool}
	for _, name := range names {
		flag := "--" + name
		switch value := request.Args[name].(type) {
		case bool:
			argv = append(argv, flag)
		case []string:
			for _, item := range value {
				argv = append(argv, flag, item)
			}
		default:
			argv = append(argv, flag, fmt.Sprint(value))
		}
	}
	if words, ok := request.Args[keyArgs].([]string); ok {
		argv = append(argv, words...)
	}
	return argv
}
