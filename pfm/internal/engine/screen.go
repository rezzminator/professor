package engine

import (
	"maps"
	"slices"
	"strings"
)

// CodexExec is the Codex subcommand that runs one turn with no terminal.
const CodexExec = "exec"

// codexPassthrough lists the arguments that make a Codex run no session: the launcher adds no persona.
var codexPassthrough = map[string]bool{
	"login": true, "logout": true, "mcp": true, "mcp-server": true, "app-server": true, "completion": true,
	"sandbox": true, "debug": true, "apply": true, "cloud": true, "features": true, "help": true,
	"--version": true, "-V": true, "--help": true, "-h": true,
}

// CodexPassesThrough reports a word that makes a Codex run no session.
func CodexPassesThrough(word string) bool { return codexPassthrough[word] }

// codexValueFlags are Codex's top-level options that take the next argument as their value, so a
// value spelled like a subcommand (`--cd sandbox`, `-m review`) is never read as one.
var codexValueFlags = map[string]bool{
	"-c": true, "--config": true, "--enable": true, "--disable": true, "-i": true, "--image": true,
	"-m": true, "--model": true, "-p": true, "--profile": true, "-s": true, "--sandbox": true,
	"-a": true, "--ask-for-approval": true, "-C": true, "--cd": true, "--add-dir": true,
	"--local-provider": true, "--remote": true, "--remote-auth-token-env": true,
}

// codexNoScreen are codex-cli 0.162.1's subcommands (aliases included) that open no TUI: the
// pass-through ones and these; `resume` and `fork` open one. `agents` browses the shared
// daemon's sessions, so it never runs in-process.
var codexNoScreen = func() map[string]bool {
	set := map[string]bool{
		"agents": true, CodexExec: true, "e": true, "review": true, "plugin": true, "remote-control": true,
		"app": true, "update": true, "doctor": true, "a": true, "queue": true, "archive": true,
		"delete": true, "migrate-rollouts": true, "unarchive": true, "exec-server": true,
	}
	maps.Copy(set, codexPassthrough)
	return set
}()

// CodexSubcommand is a Codex launch's first positional argument, empty for none or past a "--";
// help reports a help or version flag before it.
func CodexSubcommand(args []string) (subcommand string, help bool) {
	return subcommandOf(args, codexValueFlags, "--help", "-h", "--version", "-V")
}

// CodexOpensScreen reports a Codex launch that opens the TUI: no subcommand, a prompt, `resume` or `fork`.
func CodexOpensScreen(args []string) bool {
	subcommand, help := CodexSubcommand(args)
	return !help && !codexNoScreen[subcommand]
}

// openCodeValueFlags are OpenCode's top-level options with a value; openCodeNoScreen are opencode 1.19.6's
// subcommands that open no TUI: `attach` and `pr` open one, and any other word is the project's folder.
var (
	openCodeValueFlags = map[string]bool{
		"--log-level": true, "--port": true, "--hostname": true, "--mdns-domain": true, "--cors": true,
		"-m": true, "--model": true, "-s": true, "--session": true, "--prompt": true, "--agent": true,
		"--replay-limit": true,
	}
	openCodeNoScreen = map[string]bool{
		"completion": true, "acp": true, "mcp": true, "run": true, "debug": true, "providers": true, "auth": true,
		"agent": true, "upgrade": true, "uninstall": true, "serve": true, "web": true, "models": true, "stats": true,
		"export": true, "import": true, "github": true, "session": true, "plugin": true, "plug": true, "db": true,
	}
)

// OpenCodeOpensScreen reports an OpenCode launch that opens the TUI.
func OpenCodeOpensScreen(args []string) bool {
	subcommand, help := subcommandOf(args, openCodeValueFlags, "--help", "-h", "--version", "-v")
	return !help && !openCodeNoScreen[subcommand]
}

func subcommandOf(args []string, valueFlags map[string]bool, helpFlags ...string) (subcommand string, help bool) {
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case slices.Contains(helpFlags, arg):
			return "", true
		case arg == "--":
			return "", false
		case valueFlags[arg]:
			index++
		case strings.HasPrefix(arg, "-"):
		default:
			return arg, false
		}
	}
	return "", false
}
