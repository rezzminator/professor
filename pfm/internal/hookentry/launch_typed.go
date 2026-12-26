package hookentry

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/charmbracelet/x/term"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// launchContext is the context Launch starts from; a test hands its tmux
// calls a fake runner through it (tmux.WithClientRunner).
var launchContext = context.Background

// typedAtTerminal reports that the launch was typed at a terminal, which can show the chat; a test seam.
var typedAtTerminal = func() bool { return term.IsTerminal(os.Stdin.Fd()) }

// Launch is the managed Claude launcher entry.
func Launch(args []string, stdout, stderr io.Writer, runtime config.Runtime, env paths.Env) int {
	return LaunchWith(args, stdout, stderr, runtime, env, nil)
}

// launcherSeatAccount picks the fleet primary unless the shell explicitly chose
// a different account; the login default is not an operator choice.
func launcherSeatAccount(runtime config.Runtime, primary int, env paths.Env) (string, int) {
	configDir := config.AmbientClaudeConfigDirFrom(env)
	if claudelaunch.InheritedConfigDir(env.Get) {
		configDir = ""
	}
	if configDir == "" {
		if account, found := runtime.Config.AccountByID(primary); found {
			configDir = account.ConfigDir
		}
	}
	accountID := primary
	for _, account := range runtime.Config.Accounts {
		if configDir != "" && filepath.Clean(account.ConfigDir) == filepath.Clean(configDir) {
			accountID = account.ID
			break
		}
	}
	return configDir, accountID
}

// launcherPrefs is the posture of account id for a seat at configDir. A dir of no account takes the
// posture and no account's claude.settings overlay.
func launcherPrefs(machine config.Config, id int, configDir string) config.ClaudePrefs {
	prefs := machine.EffectiveClaude(id)
	if configDir != "" && machine.AccountOwningConfigDir(configDir) != id {
		prefs.Settings = machine.Claude.Settings
	}
	return prefs
}

func launchBackend(ctx context.Context, requested string) (spawn.BackendChoice, error) {
	return chat.BirthBackend(ctx, "hook.launch", requested)
}

// launchTyped starts the Claude chat a person typed: pfm's launch line around the words, which stay as typed.
func launchTyped(
	ctx context.Context, choice spawn.BackendChoice, request claudelaunch.Request, cwd string,
	stdout, stderr io.Writer, runtime config.Runtime, env paths.Env, runner deps.Runner,
) int {
	const verb = "pfm internal launch"
	session, resuming, continuing := action.LauncherIdentity(request.Args)
	verbs := chatrouter.NewVerbs(&runtime, obs.Runner(runner), env, stderr)
	if choice.Backend == spawn.BackendHerdr && resuming && !continuing && session != "" {
		// The rebound seat's host replaces this process through the pane's own terminal, as a typed
		// chat does: the hook's captured stdout would only print its dispatch line.
		handled, code := chat.ResumeRestoredSeat(ctx, session, verbs.RestoredStart(), os.Stdout, stderr, runtime)
		if handled {
			return code
		}
	}
	prefs := launcherPrefs(runtime.Config, request.Account, request.ConfigDir)
	machine := config.Config{
		Claude: prefs, Accounts: runtime.Config.Accounts,
		MCPServers: runtime.Config.MCPServers, MCP: runtime.Config.MCP,
	}
	request.Account = 0 // ConfigDir already came from launcherSeatAccount.
	request.Dir = cwd
	launch, err := claudelaunch.Render(request, machine)
	if err != nil {
		fmt.Fprintf(stderr, "%s: build Claude command: %v\n", verb, err)
		return 1
	}
	if warning := claudelaunch.PromptWarning(request, machine); warning != "" &&
		launchnotice.HoldCancellable(stderr, verb, []string{warning}) {
		fmt.Fprintln(stderr, verb+": cancelled at the warning — the chat was not started")
		return 130
	}
	set, unset := launch.Recipe(os.Environ())
	return startTyped(ctx, verb, verbs, chatrouter.TypedRequest{
		Terminal: chatrouter.FreshTerminal(choice, pfmengine.Claude),
		Recipe: chatrouter.SeatRecipe{
			Engine: pfmengine.Claude, Binary: launch.Binary, Real: true, Name: request.Name,
			CostLedger: prefs.CostLedger, Unset: unset,
			// Nested inside a tmux pfm does not own, the outer pane already keeps the chat alive: closing it
			// ends the chat instead of leaving a Claude nobody can see.
			Tied: resolve.CallerEnvironmentFrom(env).TMUX != "",
		},
		Directory: cwd, Home: request.ConfigDir,
		Env:  append(set, paths.EnvStateDB+"="+runtime.Paths.StateDB),
		Args: launch.Own, Words: launch.Typed,
		New: !resuming && !continuing, Session: session,
	}, stdout, stderr)
}

// startTyped starts a typed chat through crosschat, in the terminal it was typed in where that can show it. It
// returns once the chat has a tab of its own, or has ended when there is no terminal to show it in.
func startTyped(
	ctx context.Context, verb string, verbs chatrouter.Verbs, request chatrouter.TypedRequest, stdout, stderr io.Writer,
) int {
	if request.Terminal.Choice.Backend == spawn.BackendTmux && !typedAtTerminal() {
		return waitTyped(ctx, verb, verbs, request, stdout, stderr)
	}
	command, err := verbs.Typed(ctx, request)
	if err == nil && command != nil {
		err = LaunchExec(command.Argv[0], command.Argv, command.Env)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", verb, err)
		return 1
	}
	return 0
}

// pfmCommand is this pfm run with words, on the config it runs with.
func pfmCommand(runtime config.Runtime, words ...string) (path string, argv []string, err error) {
	path, err = os.Executable()
	if err != nil {
		return "", nil, fmt.Errorf("resolve running executable: %w", err)
	}
	argv = []string{os.Args[0]}
	if runtime.Config.Path != "" {
		argv = append(argv, "--config", runtime.Config.Path)
	}
	return path, append(argv, words...), nil
}

// execSeatHost makes this process the supervisor of its own pane's seat; it returns only on failure.
func execSeatHost(seatID string, runtime config.Runtime) error {
	executable, argv, err := pfmCommand(runtime, "internal", "seat-host", seatID)
	if err != nil {
		return err
	}
	if err := LaunchExec(executable, argv, os.Environ()); err != nil {
		return fmt.Errorf("exec native supervisor: %w", err)
	}
	return nil
}
