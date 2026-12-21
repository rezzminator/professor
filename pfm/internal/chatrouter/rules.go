package chatrouter

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// positionals is a verb on n positionals, passed as crosschat's `args`.
func positionals(n int) func(Parsed, Inputs, map[string]any) bool {
	return func(parsed Parsed, _ Inputs, args map[string]any) bool {
		if len(parsed.Positional) != n {
			return false
		}
		setArgs(args, parsed.Positional...)
		return true
	}
}

// oneChat is a verb on exactly one chat.
var oneChat = positionals(1)

// withJSON is fill, plus the verb's JSON, which pfm reads into its own shapes.
func withJSON(fill func(Parsed, Inputs, map[string]any) bool) func(Parsed, Inputs, map[string]any) bool {
	return func(parsed Parsed, inputs Inputs, args map[string]any) bool {
		args[flagJSON] = true
		return fill(parsed, inputs, args)
	}
}

// addCaller sets key to the calling chat when pfm knows it.
func addCaller(args map[string]any, inputs Inputs, key string) {
	if inputs.Caller != "" {
		args[key] = inputs.Caller
	}
}

var jsonResolved = flagRule{kind: resolvedFlag}

// verbs is every pfm chat verb crosschat can take over. Absent: modal, whoami, help (never handed
// over), `ls --reap` (pfm's tmux servers), and status and watch (pfm's own path, by the owner's ruling).
var verbs = map[string]verbRule{
	verbNew: {mode: aroundName, flags: map[string]flagRule{
		keyName: {kind: valueFlag}, "engine": jsonResolved, "cwd": jsonResolved, "account": jsonResolved,
		"cache": jsonResolved, "backend": jsonResolved, "harness-prompt": jsonResolved,
		keyModel: jsonResolved, "effort": jsonResolved, "prompt-file": {kind: valueFlag},
		"attach": {kind: boolFlag},
	}, exec: true, fill: fillNew},
	"open":    {exec: true, fill: oneChat},
	"switch":  {exec: true, fill: oneChat},
	"last":    {fill: oneChat},
	"capture": {fill: oneChat},
	"unkill":  {fill: oneChat},
	"end":     {fill: oneChat},
	"kill":    {fill: oneChat},
	"recover": {fill: oneChat},
	"resolve": {fill: oneChat},
	"find":    {fill: oneChat},
	"read": {
		flags: map[string]flagRule{"tail": {kind: numberFlag}, "condensed": {kind: boolFlag}},
		fill: func(parsed Parsed, inputs Inputs, args map[string]any) bool {
			if _, given := args["tail"]; !given { // pfm reads one entry when no --tail is given
				args["tail"] = "1"
			}
			return oneChat(parsed, inputs, args)
		},
	},
	"stream": {flags: map[string]flagRule{
		"filter": {kind: valueFlag}, "margin": {kind: numberFlag}, "from-start": {kind: boolFlag},
		"raw": {kind: boolFlag}, "no-follow": {kind: boolFlag},
	}, exec: true, fill: oneChat},
	// pfm's --now is its --force-now; --allow-unsigned has no word in crosschat's call and stays pfm's.
	verbCall: {mode: stopFirst, flags: map[string]flagRule{
		"now": {kind: boolFlag, to: "force-now"}, "force-now": {kind: boolFlag}, "then": {kind: repeatFlag},
		"file": jsonResolved, "to": jsonResolved,
	}, fill: fillCall},
	// pfm's ask --json (a turn's own shape) and --progress (turns to stderr) have no word in crosschat's ask.
	verbAsk: {mode: stopFirst, flags: map[string]flagRule{
		"timeout": {kind: numberFlag}, "settle": {kind: numberFlag}, "now": {kind: boolFlag},
		flagJSON: {kind: boolFlag, kept: true}, "progress": {kind: boolFlag, kept: true},
	}, fill: fillAsk},
	// set, ls and rm travel together: crosschat's store is the one place its schedules live.
	verbSchedule: {flags: map[string]flagRule{
		flagEvery: {kind: valueFlag}, "in": {kind: valueFlag}, "at": {kind: valueFlag}, "prompt": {kind: valueFlag},
		flagJSON: jsonResolved,
	}, fill: fillSchedule},
	"keys": {flags: map[string]flagRule{
		"delay": {kind: delayFlag}, "literal": {kind: boolFlag}, "capture": {kind: boolFlag},
	}, fill: func(parsed Parsed, _ Inputs, args map[string]any) bool {
		if len(parsed.Positional) < 2 {
			return false
		}
		setArgs(args, parsed.Positional...)
		return true
	}},
	verbName: {fill: func(parsed Parsed, _ Inputs, args map[string]any) bool {
		if len(parsed.Positional) != 2 {
			return false
		}
		args[keyChat] = parsed.Positional[0]
		setArgs(args, parsed.Positional[1])
		return true
	}},
	"history": {fill: func(parsed Parsed, _ Inputs, args map[string]any) bool {
		// A third positional is pfm's project slug, which crosschat's form has no word for.
		if len(parsed.Positional) == 2 {
			if _, err := strconv.Atoi(parsed.Positional[1]); err != nil {
				return false
			}
		}
		if len(parsed.Positional) < 1 || len(parsed.Positional) > 2 {
			return false
		}
		setArgs(args, parsed.Positional...)
		return true
	}},
	"save": {fill: func(parsed Parsed, inputs Inputs, args map[string]any) bool {
		// A second positional is a transcript path pfm saves instead of the caller's own.
		addCaller(args, inputs, keyChat)
		return oneChat(parsed, inputs, args)
	}},
	"space": {fill: func(parsed Parsed, inputs Inputs, args map[string]any) bool {
		addCaller(args, inputs, keyChat)
		setArgs(args, parsed.Positional...)
		return len(parsed.Positional) <= 1
	}},
	"reload": {mode: anywhere, flags: map[string]flagRule{
		keyModel: {kind: valueFlag}, "effort": {kind: valueFlag}, "new": {kind: boolFlag},
		"then": {kind: repeatFlag}, "force": {kind: boolFlag},
	}, fill: func(parsed Parsed, inputs Inputs, args map[string]any) bool {
		addCaller(args, inputs, keyChat)
		return len(parsed.Positional) == 0
	}},
	"branch": {mode: stopFirst, flags: map[string]flagRule{
		"session-id": {kind: valueFlag, to: keyChat}, "cwd": {kind: valueFlag, to: "directory"},
		keyName: {kind: valueFlag},
	}, fill: func(parsed Parsed, inputs Inputs, args map[string]any) bool {
		if len(parsed.Positional) > 1 || (len(parsed.Positional) == 1 && parsed.Has(keyName)) {
			return false
		}
		if len(parsed.Positional) == 1 { // pfm's positional is the fork's name
			args[keyName] = parsed.Positional[0]
		}
		if !parsed.Has("session-id") {
			addCaller(args, inputs, keyChat)
		}
		return true
	}},
	"ls": {
		flags: map[string]flagRule{flagAll: jsonResolved, "a": jsonResolved, flagJSON: jsonResolved},
		fill: withJSON(func(parsed Parsed, _ Inputs, _ map[string]any) bool {
			// crosschat lists the running chats; pfm filters them to the repo and renders its own shape.
			return len(parsed.Positional) == 0 || (len(parsed.Positional) == 1 && parsed.Positional[0] == flagAll)
		}),
	},
}

// ParseVerb reads a pfm chat verb's arguments by its rule; ok false is a verb or flag crosschat's form
// cannot express, so the command stays pfm's.
func ParseVerb(verb string, args []string) (Parsed, bool) {
	rule, ok := verbs[verb]
	if !ok || verb == "read" && ReadsExcerpt(args) {
		return Parsed{}, false
	}
	parsed := Parsed{Verb: verb, Flags: map[string][]string{}}
	open := true
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if open && arg == "--" {
			parsed.Positional = append(parsed.Positional, args[index+1:]...)
			break
		}
		if !open || len(arg) < 2 || arg[0] != '-' {
			if !open && looksLikeFlag(rule, arg) {
				return Parsed{}, false // pfm's own parser may read it as a flag; let it decide
			}
			parsed.Positional = append(parsed.Positional, arg)
			open = rule.mode == anywhere ||
				rule.mode == aroundName && len(parsed.Positional) == 1 && !parsed.Has(keyName)
			continue
		}
		name, value, inline := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		flag, known := rule.flags[name]
		if !known {
			return Parsed{}, false
		}
		if flag.kind == boolFlag || flag.kind == resolvedFlag && isBoolResolved(verb, name) {
			if inline && value != "true" {
				return Parsed{}, false
			}
			parsed.Flags[name] = append(parsed.Flags[name], "true")
			continue
		}
		if !inline {
			if index+1 >= len(args) {
				return Parsed{}, false
			}
			index++
			value = args[index]
		}
		parsed.Flags[name] = append(parsed.Flags[name], value)
	}
	return parsed, true
}

// boolResolved are the resolved flags that take no value.
var boolResolved = map[string]map[string]bool{
	verbSchedule: {flagJSON: true},
	"ls":         {flagAll: true, "a": true, flagJSON: true},
}

func isBoolResolved(verb, name string) bool { return boolResolved[verb][name] }

// looksLikeFlag is a word after the flags end that names one of the verb's flags.
func looksLikeFlag(rule verbRule, arg string) bool {
	if len(arg) < 2 || arg[0] != '-' {
		return false
	}
	name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
	_, known := rule.flags[name]
	return known
}

// ReadsExcerpt is `chat read`'s test for its excerpt-file form (a regular file, never a .jsonl
// transcript, as the first argument), which only pfm reads.
func ReadsExcerpt(args []string) bool {
	if len(args) == 0 {
		return false
	}
	info, err := os.Stat(args[0])
	return err == nil && info.Mode().IsRegular() && filepath.Ext(args[0]) != ".jsonl"
}
