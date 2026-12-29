package claudelaunch

import (
	"fmt"
	"path/filepath"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// KeptChoices is what a relaunch rendered from the current config takes from
// the argv the chat last ran on: the choices a person made for that chat.
type KeptChoices struct {
	Model, Effort string
	// PromptFile is the chat's own prompt file (a role's, a workbench's or
	// --harness-prompt's), never the fleet prompt a clone generated.
	PromptFile string
	// Args are the flags pfm never renders, as typed.
	Args []string
	// Dropped names each flag that is neither kept nor pfm's own.
	Dropped []string
}

// flagWords is how many words after a flag are its value.
type flagWords int

const (
	noWord flagWords = iota
	oneWord
	optionalWord // the next word unless it is a flag
	manyWords    // every word up to the next flag
)

// keptFlags is the keep-list: the Claude flags a person types that no config
// key derives. --model, --effort, --system-prompt-file and --mcp-config are
// pfm's too, and ReadKeptChoices tells the person's apart; the permission flags
// are CapPermissions'.
// A caller's own --settings is not kept: the launch merged it into pfm's one
// payload, where it cannot be told from the config of that day.
var keptFlags = map[string]flagWords{
	"--add-dir":                   manyWords,
	"--allowedTools":              manyWords,
	"--allowed-tools":             manyWords,
	"--disallowedTools":           manyWords,
	"--disallowed-tools":          manyWords,
	"--tools":                     manyWords,
	"--betas":                     manyWords,
	"--agent":                     oneWord,
	"--agents":                    oneWord,
	flagSystemPrompt:              oneWord,
	"--append-system-prompt":      oneWord,
	"--append-system-prompt-file": oneWord,
	"--fallback-model":            oneWord,
	"--plugin-dir":                oneWord,
	"--setting-sources":           oneWord,
	"--strict-mcp-config":         noWord,
	"--chrome":                    noWord,
	"--no-chrome":                 noWord,
	"--ide":                       noWord,
	"--verbose":                   noWord,
}

// renderedFlags are the flags pfm renders or a launch names its session by.
var renderedFlags = map[string]flagWords{
	flagModel: oneWord, flagEffort: oneWord, flagPromptFile: oneWord, flagMCPConfig: oneWord,
	flagSettings: oneWord, flagName: oneWord, flagNameShort: oneWord, flagSessionID: oneWord,
	flagResume: optionalWord, flagResumeShort: optionalWord, flagRemoteControl: optionalWord,
	flagContinue: noWord, flagContinueShort: noWord, flagForkSession: noWord,
	flagAllowBypass: noWord, flagBypass: noWord, flagPermissionMode: oneWord,
}

// typedFlag is one flag of a recorded Claude argv with the words that are its
// value; start and end bound them in the argv.
type typedFlag struct {
	name, value string
	start, end  int
	kept, known bool // on the keep-list; on it or pfm's own
	empty       bool // it takes a value and has none
}

// valueEnd is the index of the last word of the value of the flag at args[index], index itself when it has none.
func valueEnd(args []string, index int, words flagWords) int {
	for words != noWord && index+1 < len(args) && (words == oneWord || !strings.HasPrefix(args[index+1], "-")) {
		index++
		if words != manyWords {
			break
		}
	}
	return index
}

// typedFlags splits args, a Claude argv without its binary. A word belonging to
// no flag is the birth prompt or a path and is left out.
func typedFlags(args []string) []typedFlag {
	var flags []typedFlag
	for index := 0; index < len(args) && args[index] != "--"; index++ {
		if !strings.HasPrefix(args[index], "-") {
			continue
		}
		flag := typedFlag{start: index}
		var inline bool
		flag.name, flag.value, inline = strings.Cut(args[index], "=")
		words, kept := keptFlags[flag.name]
		flag.kept, flag.known = kept, kept
		if !kept {
			words, flag.known = renderedFlags[flag.name]
		}
		if !inline {
			if index = valueEnd(args, index, words); index > flag.start && words != manyWords {
				flag.value = args[index]
			}
		}
		flag.end = index + 1
		flag.empty = !inline && words != noWord && flag.end == flag.start+1
		flags = append(flags, flag)
	}
	return flags
}

// ReadKeptChoices reads args, a recorded Claude argv without its binary, for
// the chat of home. The birth prompt is never kept.
func ReadKeptChoices(args []string, home string) KeptChoices {
	var kept KeptChoices
	for _, flag := range typedFlags(args) {
		typed := args[flag.start:flag.end]
		switch {
		case !flag.known:
			kept.Dropped = append(kept.Dropped, NotKept(flag.name))
		case flag.kept && !flag.empty:
			kept.Args = append(kept.Args, typed...)
		case flag.name == flagModel:
			kept.Model = flag.value
		case flag.name == flagEffort:
			kept.Effort = flag.value
		case flag.name == flagPromptFile && !fleetPromptFile(flag.value):
			kept.PromptFile = flag.value
		case flag.name == flagMCPConfig && flag.value != "" && filepath.Dir(flag.value) != paths.ClaudeMCPConfigDir(home):
			kept.Args = append(kept.Args, typed...)
		}
	}
	return kept
}

// NotKept names a saved flag a relaunch leaves out.
func NotKept(flag string) string {
	return fmt.Sprintf("saved launch flag %s is not one a relaunch keeps; dropped", flag)
}

// fleetPromptFile reports the fleet prompt some clone generated: the config
// decides whether a launch carries it, and which clone's.
func fleetPromptFile(path string) bool {
	return strings.HasSuffix(path, paths.GeneratedHarnessPromptIn(string(filepath.Separator), pfmengine.Claude))
}
