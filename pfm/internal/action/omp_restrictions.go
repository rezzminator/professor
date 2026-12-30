package action

import (
	"fmt"
	"slices"
	"strings"
)

// The omp flags that hold a chat to less than omp's own defaults allow, by whether a value follows: without
// --approval-mode omp approves every tool call by itself.
var (
	ompRestrictingFlags      = []string{"--untrusted-project", "--no-tools", "--no-pty"}
	ompRestrictingValueFlags = []string{"--approval-mode", "--max-cost", "--max-time"}
)

// ompRestriction is the restricting flag at args[index] as a relaunch carries it, nil when that word is none; next
// is the index of its last word. A recorded one that cannot be carried is an error: the chat would come back with
// more permission than it had.
func ompRestriction(args []string, index int) (words []string, next int, err error) {
	flag, value, joined := strings.Cut(args[index], "=")
	switch {
	case slices.Contains(ompRestrictingFlags, flag):
		if joined {
			return nil, index, fmt.Errorf("the saved launch gives %s a value omp does not take: %q", flag, value)
		}
		return []string{flag}, index, nil
	case !slices.Contains(ompRestrictingValueFlags, flag):
		return nil, index, nil
	case !joined && index+1 < len(args):
		index++
		value = args[index]
	}
	if value == "" {
		return nil, index, fmt.Errorf("the saved launch restricts the chat by %s without its value", flag)
	}
	return []string{flag, value}, index, nil
}

// CarryOMPRestrictions is args, the omp argv a restored chat is about to start with, and before its prompt every
// restricting flag of saved, the chat's last argv, that args does not set itself.
func CarryOMPRestrictions(saved, args []string) ([]string, error) {
	_, _, kept, _, err := OMPKeptChoices(saved)
	if err != nil {
		return nil, err
	}
	end := slices.Index(args, "--")
	if end < 0 {
		end = len(args)
	}
	var carried []string
	for index := 0; index < len(kept); index++ {
		words, next, err := ompRestriction(kept, index)
		if err != nil {
			return nil, err
		}
		if words == nil { // an extension and its file: the new argv names its own
			index++
			continue
		}
		index = next
		if !slices.ContainsFunc(args[:end], func(word string) bool {
			name, _, _ := strings.Cut(word, "=")
			return name == words[0]
		}) {
			carried = append(carried, words...)
		}
	}
	return slices.Concat(args[:end], carried, args[end:]), nil
}
