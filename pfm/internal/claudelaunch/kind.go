package claudelaunch

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

// Kind is what a Claude command line starts.
type Kind int

const (
	// KindChat is an interactive chat in this terminal.
	KindChat Kind = iota
	// KindHeadless is a session with no chat in this terminal: a print run or a background agent.
	KindHeadless
	// KindCommand starts no session of the person's here: a subcommand, help, the version or one of Claude
	// Code's own processes.
	KindCommand
)

// commandWords are Claude Code's subcommands: those its help lists, the ones it hides (bridge, daemon, project,
// rc, remote, remote-control, self-hosted-runner, sync) and config, which older versions had. A command newer
// than this list is found in Claude Code's own help (HelpLists).
var commandWords = map[string]bool{
	"accept-program": true, "agents": true, "attach": true, "auth": true, "auto-mode": true, "bridge": true,
	"config": true, "daemon": true, "doctor": true, "gateway": true, "import": true, "install": true, "kill": true,
	"logs": true, "mcp": true, "plugin": true, "plugins": true, "project": true, "purge": true, "rc": true,
	"remote": true, "remote-control": true, "respawn": true, "rm": true, "self-hosted-runner": true,
	"setup-token": true, "stop": true, "sync": true, "ultrareview": true, "update": true, "upgrade": true,
}

// commandFlags make a run no session, whatever stands beside them; the long unknown ones start Claude Code's own
// processes, as every flag under commandFlagPrefixes does.
var (
	commandFlags = map[string]bool{
		"-h": true, "--help": true, "-v": true, "--version": true, "--update": true, "--upgrade": true,
		"--check-settings-text": true, "--chrome-native-host": true, "--claude-in-chrome-mcp": true,
		"--computer-use-mcp": true, "--eval-mock-server": true, "--handle-uri": true,
		"--print-signed-cache-roots": true, "--rc-folder-check": true, "--runner-declares": true,
		"--settings-schema": true, "--voice-call-helper": true,
	}
	commandFlagPrefixes = []string{"--bg-", "--daemon-"}
	headlessFlags       = map[string]bool{
		"-p": true, "--print": true, flagOutputFormat: true, "--bg": true, "--background": true,
	}
)

const flagOutputFormat = "--output-format"

// otherFlags are the flags with a value that neither a relaunch keeps (keptFlags) nor pfm renders (renderedFlags).
var otherFlags = map[string]flagWords{
	"--autocompact": oneWord, "--debug-file": oneWord, "--environment": oneWord, "--input-format": oneWord,
	"--json-schema": oneWord, "--max-budget-usd": oneWord, "--max-turns": oneWord, flagOutputFormat: oneWord,
	"--permission-prompt-tool": oneWord, "--permission-prompts": oneWord, "--plugin-url": oneWord,
	"--remote-control-session-name-prefix": oneWord, "--system-prompt-snapshot": oneWord,
	"--cloud": optionalWord, "-d": optionalWord, "--debug": optionalWord, "--from-pr": optionalWord,
	"--prompt-suggestions": optionalWord, "--teleport": optionalWord, "-w": optionalWord, "--worktree": optionalWord,
	"--file": manyWords,
}

// valueWords is how many words behind flag are its value, and so no prompt and no subcommand: `claude --resume
// stop` resumes the chat named stop.
func valueWords(flag string) flagWords {
	for _, table := range []map[string]flagWords{keptFlags, renderedFlags, otherFlags} {
		if words, found := table[flag]; found {
			return words
		}
	}
	return noWord
}

// KindOf is the one rule for what the arguments of a Claude command line (its binary left out) start, read as
// Claude Code reads them; word is the first word of a chat's prompt, "" for none.
func KindOf(arguments []string) (kind Kind, word string) {
	prompted := false
	for index := 0; index < len(arguments); index++ {
		argument := arguments[index]
		ended := argument == "--" // no flag follows, and a subcommand still may
		if ended {
			index++
			if index == len(arguments) {
				break
			}
			argument = arguments[index]
		}
		if ended || argument == "-" || !strings.HasPrefix(argument, "-") {
			if !prompted {
				if kind == KindChat && commandWords[argument] { // a print run's words are its prompt
					return KindCommand, ""
				}
				prompted, word = true, argument
			}
			if ended {
				break
			}
			continue
		}
		flag, _, inline := strings.Cut(argument, "=")
		switch flagKind(flag) {
		case KindCommand:
			return KindCommand, ""
		case KindHeadless:
			kind = KindHeadless
		case KindChat:
		}
		if !inline {
			index = valueEnd(arguments, index, valueWords(flag))
		}
	}
	if kind != KindChat {
		return kind, ""
	}
	return KindChat, word
}

// flagKind is what flag alone makes of a run; short flags may stand together (-cp).
func flagKind(flag string) Kind {
	if commandFlags[flag] || slices.ContainsFunc(commandFlagPrefixes, func(prefix string) bool {
		return strings.HasPrefix(flag, prefix)
	}) {
		return KindCommand
	}
	if headlessFlags[flag] {
		return KindHeadless
	}
	if strings.HasPrefix(flag, "--") {
		return KindChat
	}
	for _, letter := range flag[1:] {
		short := "-" + string(letter)
		switch {
		case commandFlags[short]:
			return KindCommand
		case headlessFlags[short]:
			return KindHeadless
		case valueWords(short) != noWord: // the rest is its value
			return KindChat
		}
	}
	return KindChat
}

var (
	commandSpelling = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	helpCommand     = regexp.MustCompile(`^ {2}([a-z][a-z0-9|-]*)`)
)

// CouldBeCommand reports whether a chat's first word is spelled as a subcommand is, so that only Claude Code's
// help can tell the two apart.
func CouldBeCommand(word string) bool { return commandSpelling.MatchString(word) }

// HelpLists reports whether help, what `claude --help` prints, lists word among its commands. A help with no
// list of commands is an error, never a no.
func HelpLists(help, word string) (bool, error) {
	_, list, found := strings.Cut(help, "\nCommands:\n")
	if !found {
		return false, errors.New("it lists no commands")
	}
	for _, line := range strings.Split(list, "\n") {
		names := helpCommand.FindStringSubmatch(line)
		if len(names) == 2 && slices.Contains(strings.Split(names[1], "|"), word) {
			return true, nil
		}
	}
	return false, nil
}
