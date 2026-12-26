package chatrouter

import (
	_ "embed"
	"fmt"
	"regexp"
	"strings"
)

// Usage is what the real `crosschat help` prints: the fake refuses a flag it does not list, and an e2e test holds
// it equal to the real binary's, so pfm sends no flag crosschat would refuse.
//
//go:embed fake_crosschat_usage.txt
var Usage string

var usageFlag = regexp.MustCompile(`--([a-z-]+)(?: ([^][|} ]+))?`)

// verbFlags are the flags of verb by Usage, and whether each takes a value; nil for a verb it does not list.
func verbFlags(verb string) map[string]bool {
	for line := range strings.Lines(Usage) {
		line, found := strings.CutPrefix(line, "  crosschat "+verb+" ")
		if !found {
			continue
		}
		flags := map[string]bool{}
		for _, match := range usageFlag.FindAllStringSubmatch(line, -1) {
			flags[match[1]] = match[2] != ""
		}
		return flags
	}
	return nil
}

// readCommand is argv, a verb and its words, as an MCP call of the verb would carry it: an error is a command line
// crosschat refuses.
func readCommand(argv []string) (map[string]any, error) {
	known := verbFlags(argv[0])
	args, words := map[string]any{}, []string{}
	for at := 1; at < len(argv); at++ {
		if argv[at] == "--" {
			words = append(words, argv[at:]...)
			break
		}
		flag, isFlag := strings.CutPrefix(argv[at], "--")
		if !isFlag {
			words = append(words, flag)
			continue
		}
		valued, listed := known[flag]
		switch {
		case !listed:
			return nil, fmt.Errorf("fake crosschat: %s takes no --%s", argv[0], flag)
		case !valued:
			args[flag] = true
		case at+1 == len(argv):
			return nil, fmt.Errorf("fake crosschat: --%s needs a value", flag)
		default:
			at++
			args[flag] = argv[at] // the last of a repeated one
		}
	}
	args[keyArgs] = words
	return args, nil
}
