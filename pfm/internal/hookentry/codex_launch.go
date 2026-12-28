package hookentry

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// codexExec runs one turn with no terminal; the flags are those every launcher passes straight through.
const (
	codexApplyCommand = "apply"
	codexExec         = "exec"
	helpFlag          = "--help"
	versionFlag       = "--version"
)

// codexPassthrough lists the arguments that make a Codex run no session: the launcher adds no persona.
var codexPassthrough = map[string]bool{
	"login": true, "logout": true, "mcp": true, "mcp-server": true, "app-server": true, "completion": true,
	"sandbox": true, "debug": true, codexApplyCommand: true, "cloud": true, "features": true, "help": true,
	versionFlag: true, "-V": true, helpFlag: true, "-h": true,
}

// codexValueFlags are Codex's top-level options that take the next argument as their value, so a
// value spelled like a subcommand (`--cd sandbox`, `-m review`) is never read as one.
var codexValueFlags = map[string]bool{
	"-c": true, codexConfigFlag: true, "--enable": true, "--disable": true, "-i": true, "--image": true,
	"-m": true, "--model": true, "-p": true, "--profile": true, "-s": true, "--sandbox": true,
	"-a": true, "--ask-for-approval": true, "-C": true, "--cd": true, "--add-dir": true,
	"--local-provider": true, "--remote": true, "--remote-auth-token-env": true,
}

// codexNonTUISubcommands are codex-cli 0.162.1's subcommands (aliases included) that open no TUI:
// the pass-through ones and these; `resume` and `fork` open one. `agents` browses the shared
// daemon's sessions, so it never runs in-process.
var codexNonTUISubcommands = func() map[string]bool {
	set := map[string]bool{
		"agents": true, codexExec: true, "e": true, "review": true, "plugin": true, "remote-control": true,
		"app": true, "update": true, "doctor": true, "a": true, "queue": true, "archive": true,
		"delete": true, "migrate-rollouts": true, "unarchive": true, "exec-server": true,
	}
	for name := range codexPassthrough {
		set[name] = true
	}
	return set
}()

// codexSessionSubcommands are the subcommands that open a TUI on an existing session.
var codexSessionSubcommands = map[string]bool{"resume": true, "fork": true}

// codexTransportFlags are the options that pick a Codex session's transport themselves: an explicit
// in-process run, or a remote app-server (codex-cli 0.162.1 refuses --no-daemon beside --remote, and
// a repeated --no-daemon).
var codexTransportFlags = map[string]bool{
	pfmengine.CodexNoDaemon: true, "--remote": true, "--remote-auth-token-env": true,
}

// CodexTransportArgs is the transport a Codex launch with these arguments gets from pfm: --no-daemon
// when it opens the TUI (no subcommand, a prompt, `resume` or `fork`) and the arguments before any
// "--" name no transport of their own; nothing otherwise. On the shared daemon a session's hooks run
// in the daemon, whose environment names no pane, so pfm could report none of its states.
func CodexTransportArgs(args []string) []string {
	subcommand, help := codexSubcommand(args)
	if help || codexNonTUISubcommands[subcommand] {
		return nil
	}
	for _, arg := range args {
		if arg == "--" {
			break
		}
		name, _, _ := strings.Cut(arg, "=")
		if codexTransportFlags[name] {
			return nil
		}
	}
	return []string{pfmengine.CodexNoDaemon}
}

// CodexTransport prints CodexTransportArgs, one argument per line, for the shell's `codex` function.
func CodexTransport(args []string, stdout, stderr io.Writer) int {
	for _, arg := range CodexTransportArgs(args) {
		if _, err := fmt.Fprintln(stdout, arg); err != nil {
			fmt.Fprintf(stderr, "pfm internal codex-transport: write %q: %v\n", arg, err)
			return 1
		}
	}
	return 0
}

// codexRunsAsInteractiveChat reports whether a Codex launch is the interactive chat of its pane. A
// help or version flag, or a pass-through subcommand, starts no chat; exec and review run
// non-interactive turns that fire the Codex hooks. The subcommand is the first positional argument
// (any other one is the prompt).
func codexRunsAsInteractiveChat(args []string) bool {
	subcommand, help := codexSubcommand(args)
	return !help && !codexPassthrough[subcommand] && subcommand != codexExec && subcommand != "review"
}

// codexSubcommand is a Codex launch's first positional argument, empty for none or past a "--";
// help reports a help or version flag before it.
func codexSubcommand(args []string) (subcommand string, help bool) {
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == helpFlag || arg == "-h" || arg == versionFlag || arg == "-V":
			return "", true
		case arg == "--":
			return "", false
		case codexValueFlags[arg]:
			index++
		case strings.HasPrefix(arg, "-"):
		default:
			return arg, false
		}
	}
	return "", false
}

// CodexLaunch applies the current primary account's Codex policy at launch time.
func CodexLaunch(args []string, stderr io.Writer, runtime config.Runtime) int {
	return CodexLaunchWith(args, stderr, runtime, nil)
}

// CodexLaunchWith is CodexLaunch with the runner of its children, the Codex binary's lookup and the
// mirror's engine-sync; nil is the real one.
func CodexLaunchWith(args []string, stderr io.Writer, runtime config.Runtime, runner deps.Runner) int {
	line, err := codexLaunchLine(args, launchPrimaryAccount(runtime, stderr), stderr, runtime, runner)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	env := paths.ApplyEnv(os.Environ(), line.unset, line.env)
	if !codexRunsAsInteractiveChat(args) {
		// A subcommand or a non-interactive turn is never the chat bound to the pane: its hooks must
		// not find the parent's Herdr pane, by Herdr name or by tmux pane.
		env = herdr.StripReporter(env)
	}
	argv := codexLaunchArgv(line.binary, line.own, args, stderr, runner)
	if err := LaunchExec(argv[0], argv, env); err != nil {
		fmt.Fprintf(stderr, "launch Codex: %v\n", err)
		return 1
	}
	return 0
}

// codexLine is a Codex launch less the arguments a person typed: pfm's own, and the variables it sets and drops.
type codexLine struct {
	binary          string
	own, env, unset []string
}

func codexLaunchLine(
	args []string, primary int, stderr io.Writer, runtime config.Runtime, runner deps.Runner,
) (codexLine, error) {
	policy := runtime.Config.EffectiveCodex(primary)
	binaryName := policy.Binary
	if binaryName == "" {
		binaryName = pfmengine.MustLookup(pfmengine.Codex).Binary
	}
	binary, err := obs.Runner(runner).LookPath(binaryName)
	if err != nil {
		return codexLine{}, fmt.Errorf("resolve Codex binary: %w", err)
	}
	line := codexLine{binary: binary, own: CodexTransportArgs(args)}
	if policy.Yolo {
		line.own = append(line.own, "--dangerously-bypass-approvals-and-sandbox")
	}
	personaArgs, envs, err := codexWorkbenchArgs(args, runtime.Paths.Home, runner, stderr)
	if err != nil {
		return codexLine{}, fmt.Errorf("launch Codex: %w", err)
	}
	line.own = append(line.own, personaArgs...)
	// PLUGIN_LOG_DIR returns as LaunchPluginLogEnv, which keeps a value environ holds.
	line.env = claudelaunch.WithEnvs(envs, action.LaunchPluginLogEnv(runtime.Config, envs))
	line.unset = append(claudelaunch.HygieneFor(runtime.Config, 0), claudelaunch.PluginLogDirEnv)
	return line, nil
}

// codexWorkbenchArgs is the persona's Codex arguments and the adopter settings' envs. A part that cannot be
// resolved is left out with a warning, the launch going on; only a workbench that does not enable Codex refuses it.
func codexWorkbenchArgs(
	args []string, home string, runner deps.Runner, stderr io.Writer,
) ([]string, map[string]string, error) {
	const prefix = "launch Codex"
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "%s: resolve cwd (%v); launching without a workbench persona\n", prefix, err)
		return nil, nil, nil
	}
	mode := workbench.New
	var model, effort, prompt bool
	for _, arg := range args {
		if codexPassthrough[arg] {
			return nil, nil, nil
		}
		if codexSessionSubcommands[arg] {
			mode = workbench.Resume
		}
		model = model || arg == "-m" || arg == "--model" || strings.HasPrefix(arg, "--model=")
		effort = effort || strings.Contains(arg, "model_reasoning_effort=")
		prompt = prompt || strings.Contains(arg, "developer_instructions=")
	}
	persona, warnings, err := action.LaunchPersona(cwd, home, pfmengine.Codex, mode)
	if err != nil {
		return nil, nil, err
	}
	warnings = append(warnings, action.PersonaMirror(persona, pfmengine.Codex, home, runner)...)
	launchnotice.Print(stderr, prefix, warnings)
	if !persona.Applies() {
		return nil, persona.Envs, nil
	}
	var inserted []string
	if persona.Model != "" && !model {
		resolved, err := pfmengine.CodexModel(persona.Model, home, paths.CodexHome(home))
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v; launching on Codex's default model\n", prefix, err)
		} else {
			inserted = append(inserted, "--model", resolved)
		}
	}
	if persona.Effort != "" && !effort {
		inserted = append(inserted, action.CodexEffortArg(persona.Effort)...)
	}
	if !prompt {
		inserted = append(inserted, action.CodexDeveloperInstructionsArg(persona.Body)...)
	}
	return inserted, persona.Envs, nil
}
