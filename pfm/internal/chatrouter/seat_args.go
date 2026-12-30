package chatrouter

import (
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// flagValue is the last value flag has in args.
func flagValue(args []string, flag string) string {
	_, value := takeFlag(args, flag)
	return value
}

// takeFlag is args without the flags of names, and the last value one of them has.
func takeFlag(args []string, names ...string) (rest []string, value string) {
	for index := 0; index < len(args); index++ {
		name, inline, joined := strings.Cut(args[index], "=")
		switch {
		case !slices.Contains(names, name):
			rest = append(rest, args[index])
		case joined:
			value = inline
		case index+1 < len(args):
			index++
			value = args[index]
		default: // a flag with no value stays for the engine to refuse
			rest = append(rest, args[index])
		}
	}
	return rest, value
}

// takeEffort is takeFlag for engine's own spelling of the effort.
func takeEffort(engine pfmengine.ID, args []string) (rest []string, effort string) {
	switch engine {
	case pfmengine.Claude:
		return takeFlag(args, "--effort")
	case pfmengine.Codex:
		for index := 0; index < len(args); index++ {
			if args[index] == "-c" && index+1 < len(args) && strings.HasPrefix(args[index+1], codexEffortKey) {
				index++
				effort = strings.Trim(strings.TrimPrefix(args[index], codexEffortKey), `"`)
				continue
			}
			rest = append(rest, args[index])
		}
		return rest, effort
	case pfmengine.OMP:
		return takeFlag(args, action.OMPThinkingFlag)
	}
	return args, "" // OpenCode's run takes crosschat's --variant itself
}

// codexSeatArgs is pfm's Codex arguments beside the caller's args: crosschat gives a screen its own --no-daemon,
// which exec does not take, and Codex refuses pfm's bypass beside a caller's sandbox or approval words.
func codexSeatArgs(own, args []string) []string {
	bounded := slices.ContainsFunc(args, func(word string) bool {
		name, _, _ := strings.Cut(word, "=")
		return slices.Contains([]string{
			action.CodexBypassFlag, "--yolo", "--sandbox", "-s", "--ask-for-approval", "-a", "--full-auto",
		}, name)
	})
	return slices.DeleteFunc(slices.Clone(own), func(word string) bool {
		return word == pfmengine.CodexNoDaemon || bounded && word == action.CodexBypassFlag
	})
}

// leadingWords counts crosschat's words before the first flag: the engine's verb and the session it is for, which
// come before every flag of pfm's. omp's turn is told by its first word, -p.
func leadingWords(engine pfmengine.ID, args []string) int {
	switch {
	case engine == pfmengine.Claude:
		return 0
	case engine == pfmengine.OMP && len(args) > 0 && args[0] == "-p":
		return 1
	}
	if at := slices.IndexFunc(args, func(word string) bool { return strings.HasPrefix(word, "-") }); at >= 0 {
		return at
	}
	return len(args)
}
