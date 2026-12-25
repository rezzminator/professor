// Command pfm manages live and resumable Claude and Codex chats.
//
// namesync_halves.go: name-sync's order, the native Herdr seats before the tmux windows.
// chat_switch_command.go: `pfm chat switch`, the argv of internal/chat's SwitchTo.
// chat_ls_command.go: `pfm chat ls`, this machine's chats and every link's, each row led by its machine.
// link_command.go: `pfm link`, `pfm internal link`, the address door a chat verb crosses a link by, and the sender a
// message carries across it.
// link_chat_verb.go: which argument of status, read, call, ask, new and kill is the {link}:{chat} target.
// chat_router.go: the chat.router switch, handing a chat verb crosschat can express to crosschat.
// install_links.go: this machine as the target of a link's update after `pfm install`.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/accounts"
	"github.com/rezzminator/professor/pfm/internal/cachedline" // answers a served status line tick from its init
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/costsink"
	_ "github.com/rezzminator/professor/pfm/internal/coverflush" // an instrumented build's counter flush
	"github.com/rezzminator/professor/pfm/internal/doctor"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/exitclose"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/hookentry"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/kill"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/picker"
	modelcostcmd "github.com/rezzminator/professor/pfm/internal/pricing/command"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/restart"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/stale"
	"github.com/rezzminator/professor/pfm/internal/statusline"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/themecmd"
	"github.com/rezzminator/professor/pfm/internal/tokens"
	"github.com/rezzminator/professor/pfm/internal/transcript/digest"
	"github.com/rezzminator/professor/pfm/internal/update"
)

const (
	chatCommand       = "chat"
	initCommand       = "init"
	indexCommand      = "index"
	headlessCommand   = "headless"
	whoamiCommand     = "whoami"
	versionCommand    = "version"
	configCommand     = "config"
	archiveCommand    = "archive"
	internalCommand   = "internal"
	reloadRunCommand  = "reload-run"
	serveCommand      = "serve"
	installCommand    = "install"
	mcpCommand        = "mcp"
	updateCommand     = "update"
	doctorCommand     = "doctor"
	checkAction       = "check"
	statuslineCommand = "statusline"
	usageHookCommand  = "usage-hook"
	staleCommand      = "stale"
	transcriptCommand = "transcript"
	restartCommand    = "restart"
	linkCommand       = "link"
)

var version = config.DevelopmentVersion

// topLevelSubcommands lists every argv[0] case for reachability and installer parity.
var topLevelSubcommands = []string{
	versionCommand, "ls", chatCommand, headlessCommand, indexCommand, doctorCommand,
	configCommand, "reap", archiveCommand, "heal", "name-sync", statuslineCommand,
	usageHookCommand, installCommand, "uninstall", "generate", updateCommand, initCommand, whoamiCommand,
	mcpCommand, internalCommand, "log", linkCommand,
	"model-cost", "tokens", transcriptCommand, "theme", restartCommand, "accounts",
}

// internalSubcommands names each runInternal branch for usage and installer parity.
var internalSubcommands = []string{
	"agent-open", "chat-server", "claude-launch", "claude-version", "clear-kill", "clear-name", "clear-close",
	"codex-launch", "codex-transport", "cost-launch", "cost-sink", "engine-guard", "epic-inject", "schedule-fire",
	"exit-close", "exit-intercept", "git-guard", "herdr-indicators", "herdr-places", "herdr-shell", "herdr-state",
	"hook-event", "kill-exit", "launch", "pcm-guard", "seat-host", "restart-run", "command-intercept",
	"launcher-repair", "orchestrator-wait", "primary-get", "primary-set", "resume-unkill", "rr-dir",
	reloadRunCommand, staleCommand, statuslineCommand, "store-guard", thenAction, "tmux-title-renudge",
	"update-check", linkCommand, "statusline-source",
}

func main() {
	// installer cannot import cmd/pfm (main package); this package-level
	// registry is the seam that tells it which pfm-shaped hook subcommands
	// THIS binary implements, so removeRetiredHookCommands only ever strips
	// a hook naming a subcommand no version of this binary's dispatch would
	// recognize (issue #24 F1) — never an operator's own `pfm doctor` or
	// `pfm internal claude-version` hook.
	installer.SetImplementedSubcommands(topLevelSubcommands, internalSubcommands)
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) (exitCode int) {
	configPath, args, err := splitGlobalConfig(args)
	if err != nil {
		fmt.Fprintf(stderr, "pfm: %v\n", err)
		printUsage(stderr)
		return 2
	}
	load := config.LoadRuntime
	if len(args) > 0 && args[0] == installCommand {
		load = config.LoadInstallRuntime // install names the marker fallback
	}
	runtime, err := load(configPath)
	if err != nil {
		if len(args) > 0 && (args[0] == versionCommand || args[0] == "--version") {
			// Version needs no config while the operator applies doctor's fix.
			return runVersion(args[1:], stdout, stderr)
		}
		// A retired command's answer reads no config: it names its successor
		// whatever state the machine config is in.
		if len(args) > 0 {
			if code, retired := answerRetiredCommand(args[0], stderr, false); retired {
				return code
			}
		}
		// Stale reads no config while the operator applies doctor's fix.
		if len(args) > 1 && args[0] == internalCommand && args[1] == staleCommand {
			return stale.Run(args[2:], stdout, stderr)
		}
		if len(args) > 1 && args[0] == internalCommand && args[1] == reloadRunCommand {
			return reloadWorkerConfigFailure(args[2:], err, stderr)
		}
		if !diagnosticCommand(args) {
			fmt.Fprintf(stderr, "pfm: config: %v\n", err)
			return 1
		}
		runtime, err = config.LoadDiagnosticRuntime(configPath)
		if err != nil {
			fmt.Fprintf(stderr, "pfm: config: %v\n", err)
			return 1
		}
		statusline := args[0] == internalCommand && len(args) > 1 && args[1] == statuslineCommand
		if args[0] == usageHookCommand || args[0] == internalCommand && !statusline {
			// A hook or launcher refused here would stop Claude starting and fail every guard open.
			fmt.Fprintf(stderr, "pfm: config: %v; running on defaults until it is fixed (pfm doctor)\n",
				runtime.ConfigError)
		}
	}
	// Before anything launches: every process pfm starts carries this
	// install's mark, the proof a later stop needs that pfm launched it.
	if err := paths.MarkProcess(runtime.Paths.Home); err != nil {
		fmt.Fprintf(stderr, "pfm: %v\n", err)
		return 1
	}
	defer config.UseConfigPath(runtime.Config.Path, runtime.Config.State)()
	runtime.Version = version
	finishLog := openActivityLog(args, runtime, stderr)
	defer func() { finishLog(exitCode) }()
	// The one place the machine config reaches a Codex rename's proof.
	spawn.UseCodexHomes(runtime.Config.CodexHomes())
	if len(args) == 0 {
		return picker.Run(nil, stdout, stderr, runtime)
	}
	switch args[0] {
	case "version", "--version":
		return runVersion(args[1:], stdout, stderr)
	case "ls":
		return picker.Run(args[1:], stdout, stderr, runtime)
	case "link":
		return runLink(args[1:], stdout, stderr, runtime)
	case "chat":
		return runChatWithRuntime(args[1:], os.Stdin, stdout, stderr, runtime, context.Background())
	case "headless":
		return runHeadless(args[1:], stdout, stderr, runtime)
	case "index":
		return runIndex(args[1:], stdout, stderr, runtime, clock.Real)
	case "log":
		return runLog(args[1:], stdout, stderr, runtime)
	case "model-cost":
		return modelcostcmd.ModelCost(args[1:], stdout, stderr, runtime)
	case "tokens":
		return tokens.Main(args[1:], stdout, stderr, runtime)
	case "accounts":
		return accounts.Main(args[1:], stdout, stderr, runtime)
	case "theme":
		return themecmd.Main(args[1:], stdout, stderr, runtime.Paths)
	case "transcript":
		return digest.Invoke(context.Background(), args[1:], stdout, stderr, digest.EnvOf(runtime.Paths))
	case "doctor":
		return doctor.Run(
			args[1:],
			stdout,
			stderr,
			runtime,
			doctor.Dependencies{ExpectedEngineCapabilities: expectedEngineCapabilities},
		)
	case "config":
		return runConfig(args[1:], stdout, stderr, runtime)
	case "reap":
		return runReap(args[1:], stdout, stderr, runtime)
	case "archive":
		return runArchive(args[1:], stdout, stderr, runtime)
	case "heal":
		return runHeal(args[1:], stdout, stderr)
	case "name-sync":
		return runNameSync(args[1:], stdout, stderr, runtime)
	case "statusline":
		return runStatuslineWithRuntime(args[1:], os.Stdin, stdout, stderr, runtime, paths.OSEnv{})
	case "usage-hook":
		return runUsageHookWithRuntime(args[1:], stdout, stderr, runtime, paths.OSEnv{})
	case "install":
		return runInstall(args[1:], stdout, stderr, runtime)
	case "uninstall":
		return runUninstall(args[1:], stdout, stderr, runtime)
	case "generate":
		return runGenerate(args[1:], stdout, stderr, runtime)
	case "update":
		return update.Run(args[1:], stdout, stderr, runtime)
	case "restart":
		return restart.Main(args[1:], stdout, stderr, runtime)
	case "init":
		return runInit(args[1:], stdout, stderr, runtime)
	case "whoami":
		return runWhoami(args[1:], stdout, stderr, runtime)
	case "mcp":
		return runMCP(args[1:], stdout, stderr, runtime)
	case "internal":
		return runInternal(args[1:], stdout, stderr, runtime)
	case "help", "-h", "--help":
		printUsage(stdout)
		return 0
	default:
		if code, retired := answerRetiredCommand(args[0], stderr, true); retired {
			return code
		}
		fmt.Fprintf(stderr, "pfm: unknown command %q\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	cli.WriteLines(w, []string{
		"usage: pfm [--config PATH] <command> [options]", "", "operator commands:",
		"  ls        list or pick fleet chats",
		"  chat      operate on one chat: new, open, call, ask, read, stream, name, kill, end",
		"  link      SSH links to other machines' pfm: add, ls, rename, test, rm, self",
		"  headless  run Claude or OpenCode through one isolated process interface",
		"  index     refresh the transcript index",
		"  whoami    print this chat's own tmux session name",
		"  accounts  rank the Claude accounts by limit left: --json --best; prefer N sets the primary",
		"  reap      classify the socket graveyard; --apply reclaims it",
		"  archive   move killed chats and old subagent transcripts out of sight, reversibly",
		"  heal      report or repair wedged Codex history projections",
		"  install   wire or remove the self-contained host integration",
		"  uninstall remove the self-contained host integration",
		"  generate  regenerate prompts, agents and the Codex fleet prompt from the source clone: --plan",
		"  update    update the binary; check, adopt, pin, ignore, drop or accept project template baselines",
		"  init      scaffold project templates once and pin their baselines",
		"  restart   restart Herdr and every pfm service that ran; Herdr chats come back: --dry-run --no-restore",
		"  config    initialize, inspect, or validate machine configuration",
		"  doctor    inspect fleet database and jail health",
		"  log       read this home's activity log: --since --level --chat --cmd --follow",
		"  model-cost the model price table, refreshed daily: MODEL_ID --all --check --json --force",
		"  tokens    audit transcripts: where did the tokens go (--codex, --opencode, --tree SESSION|AGENT)",
		"  theme     Claude Code's theme rendered into tmux, Herdr and VS Code: status, sync, on, off",
		"  transcript digest one Claude, Codex or OpenCode transcript: show, locate, agents",
		"  version   print the pfm version", "", "wiring commands:",
		"  name-sync converge live chat window names",
		"  statusline render the native Claude status line",
		"  usage-hook the fail-open usage-limit prompt hook",
		"  mcp       list, configure, or serve registered MCP servers (stdio or loopback HTTP)",
	})
}

func diagnosticCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case doctorCommand, statuslineCommand, internalCommand, usageHookCommand:
		return true // the statusline renders a broken config on its cache segment; hooks and launchers warn
	}
	if args[0] == "chat" && len(args) > 2 && args[1] == "open" && slices.Contains(args[2:], "--restored") {
		return true // refuses the chat by name and records why on its seat, for pfm restart
	}
	return args[0] == configCommand && len(args) > 1 && (args[1] == "show" || args[1] == "validate")
}

func runMCP(
	args []string,
	stdout, stderr io.Writer,
	runtime commandRuntime,
) int {
	if len(args) == 1 && args[0] == serveCommand {
		return runMCPServe(stdout, stderr, runtime, clock.Real)
	}
	if len(args) == 4 && args[0] == serveCommand && args[1] == "--stdio" && args[2] == "--family" {
		return runMCPStdio(stdout, stderr, runtime, args[3])
	}
	if len(args) == 1 && args[0] == "ls" {
		for _, name := range config.RegisteredMCPServers() {
			server := runtime.Config.MCPServers[name]
			fmt.Fprintf(
				stdout,
				"%s\t%t\t%s\n",
				name,
				server.Enabled,
				runtime.Config.MCPServerSource(name),
			)
		}
		return 0
	}
	if len(args) != 2 || (args[1] != "enable" && args[1] != "disable") {
		fmt.Fprintln(
			stderr,
			"usage: pfm mcp ls | pfm mcp serve [--stdio --family chat] | pfm mcp <server> enable|disable",
		)
		return 2
	}
	name, action := args[0], args[1]
	if _, registered := runtime.Config.MCPServers[name]; !registered {
		fmt.Fprintf(stderr, "pfm mcp: unknown server %q (run: pfm mcp ls)\n", name)
		return 2
	}
	changed, err := config.SetMCPServer(runtime.Config, name, action == "enable")
	if err != nil {
		fmt.Fprintf(stderr, "pfm mcp %s %s: %v\n", name, action, err)
		return 1
	}
	state := "unchanged"
	if changed {
		state = "updated"
	}
	fmt.Fprintf(stdout, "%s\t%s\t%s\n", name, action+"d", state)
	return 0
}

func runVersion(args []string, stdout, stderr io.Writer) int {
	flags := cli.NewFlagSet(versionCommand, "usage: pfm version", stderr)
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	fmt.Fprintf(stdout, "pfm %s\n", config.DisplayVersion(version))
	return 0
}

func runKill(ctx context.Context, args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) (exitCode int) {
	flags := cli.NewFlagSet(
		"chat kill",
		"usage: pfm chat kill [self | id] [--exit]",
		stderr,
	)
	self := flags.Bool("self", false, "kill the calling tmux chat")
	exit := flags.Bool("exit", false, "require a live pane (a live chat is closed either way)")
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() > 1 || (*self && flags.NArg() != 0) ||
		(!*self && flags.NArg() != 1) {
		flags.Usage()
		return 2
	}

	runtime, err := config.OptionalRuntime(runtimes)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat kill: config: %v\n", err)
		return 1
	}
	database, manager, code := fleet.OpenKillManager(stderr, runtime)
	if code != 0 {
		return code
	}
	defer func() { cli.CloseResource(database, "pfm chat kill: close database", stderr, &exitCode) }()
	identifier, identityErr := resolve.NewWhoami(resolve.WhoamiDependencies{CodexSeats: pfmchat.CodexSeats(&runtime)})
	if identityErr != nil {
		fmt.Fprintf(stderr, "pfm chat kill: %v\n", identityErr)
		return 1
	}
	id := ""
	var engine pfmengine.ID
	rolloutPath := ""
	var socket, paneID string
	if flags.NArg() == 1 {
		id = flags.Arg(0)
		// The index may not have caught up with the row the picker already
		// shows — a fresh agent's transcript, a live Codex pane holding no
		// rollout file yet. A compose pass is the picker's own source of
		// truth for what exists right now, so resolving against it vouches
		// for exactly the ids the picker would let you ⌃X, and nothing else.
		// The same pass hands back the row's live tmux address so a kill of
		// a live-but-unindexed row still ends it, not just hides it.
		address, _, lookupErr := fleet.ResolveRow(ctx, database, id, stderr, &runtime)
		if lookupErr != nil {
			fmt.Fprintf(stderr, "pfm chat kill: lookup failed: %v\n", lookupErr)
			return 1
		}
		engine = address.Engine
		rolloutPath = address.RolloutPath
		socket = address.Socket
		paneID = address.PaneID
	}
	target, err := manager.Kill(ctx, kill.Request{
		Identifier:  identifier,
		ID:          id,
		Engine:      engine,
		RolloutPath: rolloutPath,
		SocketName:  socket,
		PaneID:      paneID,
		Self:        *self,
		Exit:        *exit,
	})
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat kill: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, pfmchat.KillOutcome(
		target.ID, target.SocketName, target.PaneID,
		!kill.AddressOnly(target),
	))
	return 0
}

func runUnkill(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) (exitCode int) {
	flags := cli.NewFlagSet("chat unkill", "usage: pfm chat unkill id", stderr)
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	database, manager, code := fleet.OpenKillManager(stderr, runtimes...)
	if code != 0 {
		return code
	}
	defer func() { cli.CloseResource(database, "pfm chat unkill: close database", stderr, &exitCode) }()
	removed, err := manager.Unkill(context.Background(), flags.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat unkill: %v\n", err)
		return 1
	}
	if !removed {
		fmt.Fprintf(stderr, "pfm chat unkill: %s is not killed; nothing was unkilled\n", flags.Arg(0))
		return 1
	}
	fmt.Fprintf(stdout, "unkilled %s\n", flags.Arg(0))
	return 0
}

func runInternal(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	return internalEntries(runtime).Run(clock.Real, args, cachedline.Stdin(), stdout, stderr)
}

func internalEntries(runtime commandRuntime) hookentry.HookEntries {
	return hookentry.HookEntries{
		Internal: func(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
			return runInternalEntry(args, stdin, stdout, stderr, runtime)
		},
		Usage: func(args []string, _ io.Reader, stdout, stderr io.Writer) int {
			return runUsageHookWithRuntime(args, stdout, stderr, runtime, paths.OSEnv{})
		},
	}
}

// runInternalEntry dispatches one `pfm internal` subcommand inside its hook's obs record (hookentry.HookEntries.Job).
func runInternalEntry(args []string, stdin io.Reader, stdout, stderr io.Writer, runtime commandRuntime) (exitCode int) {
	if len(args) != 0 &&
		(args[0] == "clear-kill" || args[0] == "clear-name" || args[0] == "clear-close" || args[0] == "resume-unkill") {
		return hookentry.ClearHook(args, stdin, stdout, stderr, runtime, runKill)
	}
	if len(args) != 0 && args[0] == "agent-open" {
		return hookentry.AgentOpen(args[1:], stderr, runtime)
	}
	if len(args) != 0 && args[0] == "codex-launch" {
		return hookentry.CodexLaunch(args[1:], stderr, runtime)
	}
	if len(args) != 0 && args[0] == "codex-transport" {
		return hookentry.CodexTransport(args[1:], stdout, stderr)
	}
	if len(args) != 0 && args[0] == "claude-launch" {
		return hookentry.ClaudeLaunch(args[1:], stdout, stderr, runtime, nil)
	}
	if len(args) != 0 && args[0] == "seat-host" {
		return hookentry.SeatHost(args[1:], stdout, stderr, runtime)
	}
	if len(args) != 0 && args[0] == "launch" {
		return hookentry.Launch(args[1:], stdout, stderr, runtime, nil)
	}
	if len(args) != 0 && args[0] == "launcher-repair" {
		return hookentry.LauncherRepair(args[1:], stderr, runtime)
	}
	if len(args) != 0 && args[0] == "claude-version" {
		return hookentry.ClaudeVersion(args[1:], stdout, stderr, runtime)
	}
	if len(args) != 0 && (args[0] == "herdr-state" || args[0] == "herdr-shell") {
		return hookentry.PayloadHook(args, stdin, stderr)
	}
	if len(args) != 0 && (args[0] == "cost-launch" || args[0] == "cost-sink") {
		return costsink.Main(args, stderr, paths.OSEnv{})
	}
	if len(args) != 0 && (args[0] == "git-guard" || args[0] == "store-guard" || args[0] == "pcm-guard" ||
		args[0] == "orchestrator-wait") {
		return hookentry.ToolGuard(args[0], stdin, stdout, stderr)
	}
	if len(args) != 0 && args[0] == "engine-guard" {
		return hookentry.EngineGuard(args[1:], stdin, stdout, stderr)
	}
	if len(args) != 0 && args[0] == "herdr-indicators" {
		// The painter outlives the hook's directory, often a worktree removed under it, and every scan reads it.
		if err := os.Chdir("/"); err != nil {
			fmt.Fprintf(stderr, "pfm internal herdr-indicators: leave the hook's directory: %v\n", err)
			return 1
		}
		return herdr.IndicatorsEntry(stderr, paths.OSEnv{}, pfmchat.PaintHerdrIndicators)
	}
	if len(args) != 0 && args[0] == "herdr-places" {
		return pfmchat.HerdrPlacesEntry(stderr, paths.OSEnv{}, runtime)
	}
	if len(args) != 0 && args[0] == "rr-dir" {
		return hookentry.RRDirEntry(stdin, stdout, stderr, paths.OSEnv{})
	}
	if len(args) != 0 && args[0] == "epic-inject" {
		return hookentry.EpicInject(stdin, stdout, stderr)
	}
	if len(args) != 0 && args[0] == "command-intercept" {
		reloadFront := func(ctx context.Context, args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
			return runChatReloadWithRuntime(ctx, args, stdout, stderr, runtime, paths.OSEnv{})
		}
		return hookentry.CommandIntercept(args[1:], stdin, stdout, stderr, runtime, reloadFront, pfmchat.Space)
	}
	if len(args) != 0 && args[0] == "exit-close" {
		return exitclose.TerminalVerb(args[1:], stderr)
	}
	if len(args) != 0 && args[0] == "exit-intercept" {
		return hookentry.ExitIntercept(stdin, stdout, stderr, runtime, runKill)
	}
	if len(args) != 0 && args[0] == "reload-run" {
		return runChatReloadWorkerWithRuntime(args[1:], os.Stdout, stderr, runtime, paths.OSEnv{})
	}
	if len(args) != 0 && args[0] == "restart-run" {
		return restart.Worker(args[1:], stdout, stderr, runtime)
	}
	if len(args) != 0 && args[0] == "schedule-fire" {
		return runScheduleFire(args[1:], os.Stdout, stderr, runtime)
	}
	if len(args) != 0 && args[0] == "then" {
		return hookentry.Then(args[1:], stderr, runtime)
	}
	if len(args) != 0 && args[0] == "tmux-title-renudge" {
		return hookentry.TmuxTitleRenudge(args[1:], stderr, runtime)
	}
	if len(args) != 0 && args[0] == "link" {
		return runLinkAnswer(args[1:], stdout, stderr, runtime)
	}
	if len(args) != 0 && args[0] == "update-check" {
		return hookentry.UpdateCheck(args[1:], stderr, runtime)
	}
	if len(args) != 0 && args[0] == "primary-get" {
		primary, err := fleet.PrimaryAccount(runtime.Paths, runtime.Config)
		if err != nil {
			fmt.Fprintf(stderr, "pfm internal primary-get: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, primary)
		return 0
	}
	if len(args) != 0 && args[0] == "chat-server" {
		newChat := func(ctx context.Context, argv []string, stdout, stderr io.Writer) int {
			return runChatWithRuntime(argv, strings.NewReader(""), stdout, stderr, runtime, ctx)
		}
		return hookentry.ChatServer(args[1:], stdout, stderr, runtime, newChat)
	}
	if len(args) != 0 && args[0] == "stale" {
		return stale.Run(args[1:], stdout, stderr)
	}
	if len(args) != 0 && args[0] == "statusline" {
		return runStatuslineWithRuntime(args[1:], stdin, stdout, stderr, runtime, paths.OSEnv{})
	}
	if len(args) != 0 && args[0] == "statusline-source" {
		return statusline.SourceEntry(args[1:], stderr, runtime, paths.OSEnv{})
	}
	if len(args) != 0 && args[0] == "primary-set" {
		flags := cli.NewFlagSet("internal primary-set", "usage: pfm internal primary-set <account>", stderr)
		if code, ok := cli.ParseFlags(flags, args[1:]); !ok {
			return code
		}
		if flags.NArg() != 1 {
			flags.Usage()
			return 2
		}
		account, err := strconv.Atoi(flags.Arg(0))
		if err != nil {
			flags.Usage()
			return 2
		}
		if err := fleet.SetPrimaryAccount(runtime.Paths, runtime.Config, account); err != nil {
			fmt.Fprintf(stderr, "pfm internal primary-set: %v\n", err)
			return 1
		}
		return 0
	}
	if len(args) == 0 {
		// Keep this literal pipe-joined for C15; the registry test checks branch reachability.
		fmt.Fprintln(
			stderr,
			"usage: pfm internal agent-open|chat-server|claude-launch|claude-version|clear-kill|clear-name|clear-close|codex-launch|codex-transport|command-intercept|cost-launch|cost-sink|engine-guard|epic-inject|exit-close|exit-intercept|git-guard|herdr-indicators|herdr-places|herdr-shell|herdr-state|hook-event|kill-exit|launch|launcher-repair|orchestrator-wait|pcm-guard|primary-get|primary-set|reload-run|restart-run|schedule-fire|resume-unkill|rr-dir|seat-host|stale|statusline|statusline-source|store-guard|then|tmux-title-renudge|update-check|link [options]",
		)
		return 2
	}
	if args[0] != "kill-exit" {
		return answerUnknownInternal(args, stdout, stderr, runtime)
	}
	flags := cli.NewFlagSet(
		"internal kill-exit",
		"usage: pfm internal kill-exit --engine cc|cx --id id --path path --socket path --socket-name name --pane %id",
		stderr,
	)
	engine := flags.String("engine", "", "engine name")
	id := flags.String("id", "", "chat id")
	dataPath := flags.String("path", "", "transcript or rollout path")
	socket := flags.String("socket", "", "tmux socket path")
	socketName := flags.String("socket-name", "", "tmux socket basename")
	pane := flags.String("pane", "", "tmux pane id")
	if code, ok := cli.ParseFlags(flags, args[1:]); !ok {
		return code
	}
	if flags.NArg() != 0 || *engine == "" || *id == "" ||
		*socket == "" || *socketName == "" || *pane == "" {
		flags.Usage()
		return 2
	}
	engineID, err := pfmengine.Parse(*engine)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal kill-exit: %v\n", err)
		return 1
	}
	database, err := store.Open(store.WithWarningWriter(stderr))
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal kill-exit: %v\n", err)
		return 1
	}
	defer func() { cli.CloseResource(database, "pfm internal kill-exit: close database", stderr, &exitCode) }()
	finisher, err := kill.NewFinisher(database, kill.Dependencies{
		Log:         stderr,
		Paths:       runtime.Paths,
		ClaudeRoots: runtime.Paths.Roots[pfmengine.Claude],
		CodexHomes:  runtime.Config.CodexHomes(),
	})
	if err == nil {
		err = finisher.Run(context.Background(), kill.ExitArgs{
			Engine:     engineID,
			ID:         *id,
			DataPath:   *dataPath,
			SocketPath: *socket,
			SocketName: *socketName,
			PaneID:     *pane,
		})
	}
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal kill-exit: %v\n", err)
		return 1
	}
	return 0
}
