package chatrouter

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The words more than one verb rule, mapping or renderer spells: a verb, or a pfm flag that is also
// crosschat's key for it.
const (
	verbNew  = "new"
	verbName = "name"
	verbCall = "call"
	verbAsk  = "ask"
	// verbSchedule is the verb and the tool of schedule set, ls and rm.
	verbSchedule = "schedule"
	// subSet and flagEvery are schedule set and its --every, spelled in the rule, fill and output.
	subSet    = "set"
	flagEvery = "every"
	keyChat   = "chat"
	keyArgs   = "args"
	keyName   = "name"
	keyModel  = "model"
	flagJSON  = "json"
	flagAll   = "all"
)

// flagKind is how one pfm flag crosses to crosschat.
type flagKind int

const (
	boolFlag     flagKind = iota // --x: true
	valueFlag                    // --x V: a string
	numberFlag                   // --x N: a whole number, sent as a string; another word keeps the verb pfm's
	repeatFlag                   // --x V, repeatable: a list of strings
	resolvedFlag                 // a value pfm resolves itself; Inputs or pfm's renderer carries its effect
	delayFlag                    // a Go duration: whole milliseconds, sent as a string
)

// flagRule is one pfm flag: its kind and crosschat's key for it ("" = the flag's own name).
type flagRule struct {
	kind flagKind
	to   string
	// kept marks a flag pfm parses but crosschat's verb has no word for: a command using it stays pfm's.
	kept bool
}

// parseMode is where pfm's own parser reads flags for a verb.
type parseMode int

const (
	anywhere   parseMode = iota // cli.ParseFlagsAnywhere: flags on either side of positionals
	stopFirst                   // stdlib flag: flags end at the first positional (a message body follows)
	aroundName                  // cli.ParseFlagsAroundName: flags around the first positional, the name
)

// verbRule is one verb crosschat takes over: pfm's flags it can express and how its positionals map.
// A flag missing here is one crosschat's form cannot express: the verb stays pfm's (never dropped).
type verbRule struct {
	mode  parseMode
	flags map[string]flagRule
	// exec is a verb MCP cannot carry (a terminal handed to the person, a stream): it runs as a
	// command line.
	exec bool
	// fill sets crosschat's `args` (the positionals, in the CLI's order) and the flags pfm resolves
	// itself; false keeps the verb pfm's.
	fill func(Parsed, Inputs, map[string]any) bool
}

// Parsed is a pfm verb's arguments read by its rule: each flag's values in order, then positionals.
type Parsed struct {
	Verb       string
	Flags      map[string][]string
	Positional []string
}

// Has reports whether the flag was given.
func (parsed Parsed) Has(name string) bool { return len(parsed.Flags[name]) > 0 }

// Value is the flag's last value, "" when absent.
func (parsed Parsed) Value(name string) string {
	values := parsed.Flags[name]
	if len(values) == 0 {
		return ""
	}
	return values[len(values)-1]
}

// Inputs are what pfm resolved before mapping: the calling chat and, for new, the launch.
type Inputs struct {
	// Caller is the calling chat's session id, "" when pfm does not know it.
	Caller string
	Launch Launch
}

// Launch is pfm's own launch resolution of `chat new` in crosschat's general terms.
type Launch struct {
	Engine    string   // crosschat's engine name
	Directory string   // the resolved project directory
	Home      string   // the account's engine home
	Bin       string   // the engine binary pfm would start
	Terminal  string   // "tmux"
	Env       []string // K=V pfm adds to the engine's environment
	Args      []string // engine arguments pfm adds (after `--` on a command line)
}

// Request is one crosschat verb as a tool call on crosschat's MCP server: the verb is the tool, Args
// its flags (the CLI's spelling) and its positionals under "args". Exec marks a verb MCP cannot carry,
// run as the command line Argv instead.
type Request struct {
	Tool string
	Args map[string]any
	Exec bool
}

// setArgs sets the request's positional words, crosschat's `args`.
func setArgs(args map[string]any, words ...string) {
	if len(words) > 0 {
		args[keyArgs] = slices.Clone(words)
	}
}

// RequestFor is the one mapping of a parsed pfm chat verb to crosschat's tool call; ok false keeps
// the verb pfm's.
func RequestFor(parsed Parsed, inputs Inputs) (Request, bool) {
	rule, known := verbs[parsed.Verb]
	if !known {
		return Request{}, false
	}
	args := map[string]any{}
	for name, values := range parsed.Flags {
		flag := rule.flags[name]
		target := name
		if flag.to != "" {
			target = flag.to
		}
		if flag.kept {
			return Request{}, false
		}
		last := values[len(values)-1]
		switch flag.kind {
		case resolvedFlag:
		case boolFlag:
			args[target] = true
		case valueFlag:
			args[target] = last
		case repeatFlag:
			if slices.Contains(values, "") { // pfm refuses an empty one as usage
				return Request{}, false
			}
			args[target] = slices.Clone(values)
		case numberFlag:
			number, err := strconv.Atoi(last)
			if err != nil {
				return Request{}, false
			}
			args[target] = strconv.Itoa(number)
		case delayFlag:
			delay, err := time.ParseDuration(last)
			if err != nil || delay < 0 {
				return Request{}, false
			}
			args[target] = strconv.FormatInt(delay.Milliseconds(), 10)
		}
	}
	if !rule.fill(parsed, inputs, args) || !crosses(args, parsed.Verb == verbNew) {
		return Request{}, false
	}
	exec := rule.exec && (parsed.Verb != verbNew || parsed.Has("attach"))
	return Request{Tool: parsed.Verb, Args: args, Exec: exec}, true
}

// pfmsSelf are pfm's own words for the calling chat, which crosschat's addresses do not know.
var pfmsSelf = []string{"self", "me"}

// crosses reports whether args read the same on crosschat's side: no chat named by pfm's word for
// the caller (pfm resolves it, crosschat would look for a chat of that name), and no positional word
// crosschat's command line reads as a flag (a word starting with "--"; for new, the words up to the
// "--" before pfm's engine arguments).
func crosses(args map[string]any, separated bool) bool {
	words, _ := args[keyArgs].([]string)
	for _, word := range words {
		if separated && word == "--" {
			break
		}
		if strings.HasPrefix(word, "--") || slices.Contains(pfmsSelf, word) {
			return false
		}
	}
	chat, _ := args[keyChat].(string)
	to, _ := args["to"].(string)
	for _, name := range append(strings.Split(to, ","), chat) {
		if slices.Contains(pfmsSelf, name) {
			return false
		}
	}
	return true
}

// Argv is an exec request as crosschat's command line: the verb, each flag (sorted), then the
// positional words.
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
