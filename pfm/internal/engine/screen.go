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

// The flags of omp 19.8.16 that decide where its first word is: ompBareFlags take no value, ompValueFlags always
// take the next argument, and any other flag spelled with two dashes takes the next argument unless that is a flag.
var (
	ompBareFlags = wordSet(`--allow-home --untrusted-project --continue --from-claude --from-codex
		--from-agy --no-session --no-tools --no-lsp --no-pty --no-judge --no-spotlight --offline --hide-thinking
		--advisor --wait-async --external-thinking --prewalk --no-prewalk --plan-yolo --print-thoughts
		--no-extensions --no-skills --no-rules --no-context-files --no-title --no-ui --auto-approve --yolo`)
	ompValueFlags = wordSet(`--cwd --fork --provider --model --smol --slow --preset --prewalk-into
		--plan-yolo-into --api-key --system-prompt --system-prompt-template --append-system-prompt --agent-name
		--provider-session-id --prompt-cache-key --session-dir --session-id --resume-prefix --output-schema
		--config --add-dir --hook --skill --extension -e --trusted-extension --plugin-dir --goal --max-time
		--warn-cost --max-cost --service-tier --spinner-interval --max-fps --motion --prepaint --models --tools
		--thinking --skills --only-mcp --approval-mode --output-schema-mode`)
	// ompNoScreenFlags end a launch with no chat on screen: help, the version, an export, one turn or a protocol.
	ompNoScreenFlags = wordSet(`--help -h --version -v --print -p --mode --export --alias --license --smoke-test`)
	// ompNoScreen are omp's subcommands and their aliases that open no chat; `launch` and `join` open one.
	ompNoScreen = wordSet(`help acp auth auth-broker auth-gateway agents anonymize bench browser-relay
		cleanse collab commit completions __complete compress config debug dry-balance find gc grep gallery git
		grievances images img if-bench wm-bench size-bench install login models mv plugin plugins predict ps say
		clip play share secrets session setup shell zsh bash sh read render render-system skill skills spot
		spotlight ssh stats stream update usage tiny-models token toks ttsr worktree wt search q web-search`)
)

// ompWorkerWord opens the first word of a process omp starts for itself.
const ompWorkerWord = "__omp_worker_"

// OMPOpensScreen reports an omp launch that opens the chat screen: no subcommand, and a prompt or none.
func OMPOpensScreen(args []string) bool {
	worded := false // past the first word, a word is prompt text and only a flag still decides
	for index := 0; index < len(args); index++ {
		arg := args[index]
		name, _, joined := strings.Cut(arg, "=")
		switch {
		case arg == "--":
			return true
		case !strings.HasPrefix(arg, "-"):
			if !worded && (ompNoScreen[arg] || strings.HasPrefix(arg, ompWorkerWord)) {
				return false
			}
			worded = true
		case ompNoScreenFlags[name]:
			return false
		case joined || ompBareFlags[arg]:
		case ompValueFlags[arg]:
			index++
		case strings.HasPrefix(arg, "--") || arg == "-r":
			if index+1 < len(args) && !strings.HasPrefix(args[index+1], "-") {
				index++
			}
		}
	}
	return true
}

// wordSet is the set of the words in list, which white space parts.
func wordSet(list string) map[string]bool {
	set := make(map[string]bool)
	for word := range strings.FieldsSeq(list) {
		set[word] = true
	}
	return set
}
