package chatrouter

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

func fillNew(parsed Parsed, inputs Inputs, args map[string]any) bool {
	launch := inputs.Launch
	if launch.Engine == "" || launch.Directory == "" || !parsed.Has(keyName) && len(parsed.Positional) == 0 {
		return false
	}
	args["engine"], args["directory"] = launch.Engine, launch.Directory
	positional := parsed.Positional
	if !parsed.Has(keyName) { // pfm's first positional is the name, the rest the prompt
		args[keyName] = positional[0]
		positional = positional[1:]
	}
	for _, pair := range [][2]string{{"home", launch.Home}, {"bin", launch.Bin}, {"terminal", launch.Terminal}} {
		if pair[1] != "" {
			args[pair[0]] = pair[1]
		}
	}
	if len(launch.Env) > 0 {
		args["env"] = slices.Clone(launch.Env)
	}
	var words []string
	if prompt := strings.Join(positional, " "); prompt != "" {
		if strings.HasPrefix(prompt, "-") { // crosschat's command line would read it as a flag; pfm keeps it
			return false
		}
		words = append(words, prompt)
	}
	if len(launch.Args) > 0 {
		words = append(append(words, "--"), launch.Args...)
	}
	setArgs(args, words...)
	return true
}

// callTargets is the --to values as pfm's call reads them: comma lists joined, each name trimmed,
// blanks dropped, a name given twice once.
func callTargets(values []string) []string {
	var targets []string
	for _, value := range values {
		for _, name := range strings.Split(value, ",") {
			if name = strings.TrimSpace(name); name != "" && !slices.Contains(targets, name) {
				targets = append(targets, name)
			}
		}
	}
	return targets
}

// fillCall is call: `TARGET MESSAGE...`, or `--to T[,T]... MESSAGE...`; --file replaces the message
// (a blank one beside it is no message, as pfm reads it).
func fillCall(parsed Parsed, inputs Inputs, args map[string]any) bool {
	positional := parsed.Positional
	var target []string
	if parsed.Has("to") {
		targets := callTargets(parsed.Flags["to"])
		if len(targets) == 0 {
			return false
		}
		args["to"] = strings.Join(targets, ",")
	} else {
		if len(positional) == 0 {
			return false
		}
		target, positional = positional[:1], positional[1:]
	}
	message := strings.Join(positional, " ")
	if parsed.Has("file") {
		path := parsed.Value("file")
		if len(parsed.Flags["file"]) > 1 || path == "" || strings.TrimSpace(message) != "" {
			return false
		}
		absolute, err := filepath.Abs(path) // crosschat reads it from its own working directory
		if err != nil {
			return false
		}
		args["file"] = absolute
		setArgs(args, target...)
	} else {
		if strings.TrimSpace(message) == "" {
			return false
		}
		setArgs(args, append(target, message)...)
	}
	addCaller(args, inputs, "from")
	return true
}

// fillAsk is ask: `TARGET MESSAGE...`; a blank message or a negative wait is pfm's usage error.
func fillAsk(parsed Parsed, _ Inputs, args map[string]any) bool {
	if len(parsed.Positional) < 2 || strings.TrimSpace(strings.Join(parsed.Positional[1:], " ")) == "" {
		return false
	}
	for _, name := range []string{"timeout", "settle"} {
		if seconds, err := strconv.Atoi(parsed.Value(name)); err == nil && seconds < 0 {
			return false
		}
	}
	setArgs(args, parsed.Positional[0], strings.Join(parsed.Positional[1:], " "))
	return true
}

// fillSchedule is schedule set (one of --every, --in, --at, a --prompt, at most one chat), ls
// (--json) or rm (one id): what pfm would refuse as usage stays pfm's.
func fillSchedule(parsed Parsed, inputs Inputs, args map[string]any) bool {
	if len(parsed.Positional) == 0 {
		return false
	}
	sub, rest := parsed.Positional[0], parsed.Positional[1:]
	switch sub {
	case subSet:
		when := 0
		for _, name := range []string{flagEvery, "in", "at"} {
			if parsed.Has(name) {
				when++
			}
		}
		if parsed.Has(flagJSON) || when != 1 || strings.TrimSpace(parsed.Value("prompt")) == "" || len(rest) > 1 {
			return false
		}
		if len(rest) == 0 { // pfm's chat is the caller
			if inputs.Caller == "" {
				return false
			}
			args[keyChat] = inputs.Caller
		}
	case "ls":
		if len(rest) != 0 {
			return false
		}
	case "rm":
		if id, err := strconv.ParseInt(strings.Join(rest, ""), 10, 64); len(rest) != 1 || err != nil || id <= 0 {
			return false
		}
	default:
		return false
	}
	if sub != subSet {
		for _, name := range []string{flagEvery, "in", "at", "prompt"} {
			if parsed.Has(name) {
				return false
			}
		}
	}
	if sub != "ls" && parsed.Has(flagJSON) {
		return false
	}
	setArgs(args, parsed.Positional...)
	return true
}
