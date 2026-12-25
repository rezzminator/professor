package hookentry

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// launchContext is the context Launch starts from; a test hands its tmux
// calls a fake runner through it (tmux.WithClientRunner).
var launchContext = context.Background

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

func launchNative(
	choice spawn.BackendChoice,
	request claudelaunch.Request,
	cwd string,
	_, stderr io.Writer,
	runtime config.Runtime,
) int {
	session, resuming, continuing := action.LauncherIdentity(request.Args)
	if resuming && !continuing && session != "" {
		// The rebound seat's host replaces this process through the pane's own terminal, as the
		// exec below does: the hook's captured stdout would only print its dispatch line.
		handled, code := chat.ResumeRestoredSeat(context.Background(), session, os.Stdout, stderr, runtime)
		if handled {
			return code
		}
	}
	accountID := request.Account
	prefs := launcherPrefs(runtime.Config, accountID, request.ConfigDir)
	machine := config.Config{
		Claude: prefs, Accounts: runtime.Config.Accounts,
		MCPServers: runtime.Config.MCPServers, MCP: runtime.Config.MCP,
	}
	request.Account = 0 // ConfigDir already came from launcherSeatAccount.
	request.Dir = cwd
	launch, err := claudelaunch.Render(request, machine)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal launch: build native Claude command: %v\n", err)
		return 1
	}
	if warning := claudelaunch.PromptWarning(
		request,
		machine,
	); warning != "" &&
		launchnotice.HoldCancellable(stderr, "pfm internal launch", []string{warning}) {
		return 130
	}
	identity, _, _ := action.LauncherIdentity(request.Args)
	if launch.SessionID != "" {
		identity = launch.SessionID
	}
	// The supervisor, not a birth-door process, applies the saved ledger policy.
	launch.Env = append(launch.Env, paths.EnvStateDB+"="+runtime.Paths.StateDB)
	ctx := context.Background()
	birth := spawn.HerdrRequest{
		Choice: choice,
		Paths:  runtime.Paths,
		Run: fleetdb.SeatRun{
			Binary:     launch.Binary,
			Args:       launch.Argv,
			CWD:        cwd,
			CostLedger: prefs.CostLedger,
		}.WithEnvDelta(launch.Recipe(os.Environ())),
		Seat:      fleetdb.Seat{SessionID: identity, Engine: string(pfmengine.Claude), Name: request.Name},
		UserNamed: request.Name != "",
	}
	if identity == "" {
		// A fresh chat's session is provisional until its transcript names it.
		id, err := claudelaunch.NewSessionID()
		if err != nil {
			fmt.Fprintf(stderr, "pfm internal launch: new seat id: %v\n", err)
			return 1
		}
		birth.Seat.SessionID = id
	} else {
		birth.Launch = &fleetdb.Launch{
			SessionID: identity, Engine: pfmengine.Claude, Account: accountID, Cache1H: launch.Cache1H,
		}
	}
	// A fresh launch arrives with the session id launch.go minted, so this asks for
	// every new chat, whichever id it carries; a resumed or continued one keeps the
	// space it had.
	if !resuming && !continuing {
		if _, err := spawn.BirthSpace(ctx, runtime.Paths, &birth.Choice, birth.Seat.SessionID, ""); err != nil {
			fmt.Fprintf(stderr, "pfm internal launch: %v\n", err)
		}
	}
	if !choice.InPlace {
		born, err := spawn.SpawnHerdr(ctx, birth)
		launchnotice.Print(stderr, "pfm internal launch", born.Warnings)
		if err != nil {
			fmt.Fprintf(stderr, "pfm internal launch: birth native chat: %v\n", err)
			return 1
		}
		return 0
	}
	prepared, err := spawn.PrepareHerdr(ctx, birth)
	launchnotice.Print(stderr, "pfm internal launch", prepared.Warnings)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal launch: %v\n", err)
		return 1
	}
	executable, err := os.Executable()
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal launch: resolve running executable: %v\n", err)
		return 1
	}
	argv := []string{os.Args[0]}
	if runtime.Config.Path != "" {
		argv = append(argv, "--config", runtime.Config.Path)
	}
	argv = append(argv, "internal", "seat-host", prepared.Seat.SeatID)
	if err := LaunchExec(executable, argv, os.Environ()); err != nil {
		fmt.Fprintf(stderr, "pfm internal launch: exec native supervisor: %v\n", err)
		return 1
	}
	return 0
}

func recordLauncherTmuxSeat(ctx context.Context, runtime config.Runtime, socket, identity, name string) error {
	db := fleetdb.OpenSharedState(ctx, runtime.Paths)
	defer func() { _ = db.Close() }()
	return db.PutSeat(
		ctx,
		fleetdb.Seat{
			SeatID:     socket,
			SessionID:  identity,
			Engine:     string(pfmengine.Claude),
			Backend:    spawn.BackendTmux,
			TmuxSocket: filepath.Join(runtime.Paths.TmuxDir, socket),
			TmuxPane:   "%0",
			Name:       name,
			State:      nativeSeatLive,
			UpdatedAt:  clock.Real.Now().Unix(),
		},
	)
}

// attachArguments releases the gated pane and attaches this terminal to the
// seat. Nested inside a tmux pfm does not own, the outer pane already keeps the
// chat alive, so the seat also takes destroy-unattached: killing that pane or
// its server ends the chat instead of leaving a detached seat holding a Claude
// process nobody can see. The option is set after attach-session, so the seat
// is never unattached while it is on.
func attachArguments(socketPath, startChannel, session string, nested bool) []string {
	arguments := []string{
		pfmtmux.Binary,
		"-S",
		socketPath,
		"wait-for",
		"-S",
		startChannel,
		";",
		"attach-session",
		"-t",
		session,
	}
	if nested {
		arguments = append(arguments, ";", "set-option", "-t", session, "destroy-unattached", "on")
	}
	return arguments
}

func cleanupLauncherTmuxSeat(ctx context.Context, runtime config.Runtime, socket string, stderr io.Writer) {
	db := fleetdb.OpenSharedState(ctx, runtime.Paths)
	if err := db.DeleteSeat(ctx, socket); err != nil {
		fmt.Fprintf(stderr, "pfm internal launch: remove ended tmux seat: %v\n", err)
	}
	if err := db.Close(); err != nil {
		fmt.Fprintf(stderr, "pfm internal launch: close ended tmux seat state: %v\n", err)
	}
}
