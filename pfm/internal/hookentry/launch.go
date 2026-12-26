package hookentry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/costsink"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// LaunchExec is the process-replacing seam used by launch and codex-launch.
var LaunchExec = syscall.Exec

// claudeLaunchPIDEnv carries the pid of the launcher that exec'd the real
// Claude path. exec keeps the pid, so a launcher -> shim -> launcher exec chain
// re-enters with its own pid in this marker and is refused, while a real
// Claude's child `claude` run through the shim always has a different pid and
// passes: no binary classification is needed.
const claudeLaunchPIDEnv = "PFM_CLAUDE_LAUNCH_PID"

var nonInteractiveClaudeSubcommands = map[string]bool{
	"agents": true, "mcp": true, "update": true, "install": true,
	"doctor": true, "setup-token": true, "plugin": true, "config": true,
}

func launchPassThrough(arguments []string, caller resolve.Identity, forced bool) bool {
	return forced || launchInsidePfmSocket(caller) || launchRunsNonInteractive(arguments)
}

// launchInsidePfmSocket reports a launch from inside a pfm-managed tmux socket.
func launchInsidePfmSocket(caller resolve.Identity) bool {
	if caller.Backend != spawn.BackendTmux {
		return false
	}
	_, ok := pfmengine.FromSocket(filepath.Base(caller.SocketPath))
	return ok
}

// launchRunsNonInteractive reports a run its arguments make no chat: print mode, help, a version
// query or a non-interactive subcommand.
func launchRunsNonInteractive(arguments []string) bool {
	for _, argument := range arguments {
		switch argument {
		case "-p", "--print", "--output-format", "-h", helpFlag, versionFlag, "-v":
			return true
		}
		if strings.HasPrefix(argument, "--output-format=") {
			return true
		}
	}
	for _, argument := range arguments {
		if argument == "--" || strings.HasPrefix(argument, "-") {
			continue
		}
		return nonInteractiveClaudeSubcommands[argument]
	}
	return false
}

// launchNeedsCaller reports a launch whose caller decides something. A run that makes no chat passes
// through whoever asks, and the caller then only says whether its Herdr pane names stay: with none
// in environ, the lookup, which can ask every tmux server on the box, is skipped.
func launchNeedsCaller(arguments, environ []string) bool {
	return !launchRunsNonInteractive(arguments) || len(herdr.StripPane(environ)) != len(environ)
}

func launchStartsSession(arguments []string) bool {
	for _, argument := range arguments {
		switch argument {
		case "-h", helpFlag, versionFlag, "-v":
			return false
		}
	}
	for _, argument := range arguments {
		if argument == "--" || strings.HasPrefix(argument, "-") {
			continue
		}
		return !nonInteractiveClaudeSubcommands[argument]
	}
	return true
}

// armCostLedger decides the ledger in the process owning the session lifetime; a seam so
// the launcher tests never start a sink.
var armCostLedger = costsink.PrepareCurrent

// launchIsHeadless reports a print-mode run: one prompt in, one answer out, no chat to meter.
func launchIsHeadless(arguments []string) bool {
	for _, argument := range arguments {
		if argument == "--" {
			return false
		}
		if argument == "-p" || argument == "--print" || argument == "--output-format" ||
			strings.HasPrefix(argument, "--output-format=") {
			return true
		}
	}
	return false
}

// LaunchWith is Launch, the managed Claude launcher entry, with the runner that looks up tmux; nil is the real one.
func LaunchWith(
	args []string,
	stdout, stderr io.Writer,
	runtime config.Runtime,
	env paths.Env,
	runner deps.Runner,
) int {
	if env == nil {
		env = paths.OSEnv{}
	}
	flags := cli.NewFlagSet(
		"internal launch",
		"usage: pfm internal launch --real /absolute/path [--cwd DIR] -- [claude arguments]",
		stderr,
	)
	realBinary := flags.String("real", "", "absolute path to the real Claude binary")
	cwd := flags.String("cwd", "", "working directory for the Claude pane")
	backend := flags.String("backend", runtime.Config.Chat.Backend, "chat backend: auto, tmux or herdr")
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	arguments := append([]string(nil), flags.Args()...)
	if !filepath.IsAbs(*realBinary) || strings.ContainsRune(*realBinary, '\x00') {
		flags.Usage()
		return 2
	}
	ownPID := strconv.Itoa(os.Getpid())
	if env.Get(claudeLaunchPIDEnv) == ownPID {
		fmt.Fprintf(stderr, "pfm claude launcher re-entered itself via %s; refusing to loop\n", *realBinary)
		return 127
	}
	forcedPassThrough := env.Get(claudelaunch.LaunchPassThroughEnv) == "1"
	ctx := launchContext()
	var caller resolve.Identity
	var callerErr error
	if !forcedPassThrough && launchNeedsCaller(arguments, os.Environ()) {
		environment := resolve.CallerEnvironmentFrom(env)
		identifier, err := resolve.NewWhoami(
			resolve.WhoamiDependencies{Environment: &environment, CodexSeats: chat.CodexSeats(&runtime)},
		)
		if err != nil {
			callerErr = err
		} else {
			caller, callerErr = identifier.Identify(ctx)
		}
		ctx = chat.WithCaller(ctx, "hook.launch", caller, spawn.ProvenCaller(environment, caller, callerErr))
		ctx = chat.WithHerdrServer(ctx, spawn.HerdrServerFrom(env))
	}
	if launchPassThrough(arguments, caller, forcedPassThrough) {
		environment := os.Environ()
		if !forcedPassThrough && !launchInsidePfmSocket(caller) {
			// A print, help or subcommand run is never the chat bound to the parent's Herdr pane.
			environment = herdr.StripPane(environment)
		}
		if launchStartsSession(arguments) {
			accountID := runtime.Config.AccountOwningConfigDir(config.AmbientClaudeConfigDir())
			prefs := runtime.Config.EffectiveClaude(accountID)
			environment = paths.ApplyEnv(environment, runtime.Config.ForeignAccountEnv(accountID), nil)
			// A forced pass-through carries the --settings pfm rendered, the overlay in it.
			if !forcedPassThrough {
				var err error
				overlay := runtime.Config.AccountClaudeSettings(accountID)
				arguments, err = claudelaunch.LayerSettingsArgs(arguments, overlay)
				if err != nil {
					fmt.Fprintf(stderr, "pfm internal launch: account %d claude.settings: %v\n", accountID, err)
					return 1
				}
			}
			sessionEnv := claudelaunch.SessionEnv(prefs.Settings)
			replaced := make(map[string]bool, len(sessionEnv))
			for _, entry := range sessionEnv {
				name, _, _ := strings.Cut(entry, "=")
				replaced[name] = true
			}
			filtered := make([]string, 0, len(environment)+len(sessionEnv))
			for _, entry := range environment {
				name, _, _ := strings.Cut(entry, "=")
				if !replaced[name] {
					filtered = append(filtered, entry)
				}
			}
			filtered = append(filtered, sessionEnv...)
			environment = filtered
			if !launchRunsNonInteractive(arguments) {
				arguments = claudelaunch.RefreshRemoteControl(arguments, prefs.RemoteControl, "")
			}
			if !launchIsHeadless(arguments) {
				environment, _ = armCostLedger(environment, env, prefs.CostLedger, stderr)
			}
		}
		stamped := make([]string, 0, len(environment)+1)
		for _, entry := range environment {
			if !strings.HasPrefix(entry, claudeLaunchPIDEnv+"=") {
				stamped = append(stamped, entry)
			}
		}
		stamped = append(stamped, claudeLaunchPIDEnv+"="+ownPID)
		environment = stamped
		var guard *gather.AccountGuard
		if launchStartsSession(arguments) {
			account := claudelaunch.ConfigDirFromEnv(environment)
			if account == "" {
				account = config.AmbientClaudeConfigDir()
			}
			var guardErr error
			guard, guardErr = gather.AcquireAccountGuard(account, true)
			if guardErr != nil {
				fmt.Fprintf(stderr, "pfm internal launch: %v\n", guardErr)
				return 1
			}
			if guardErr = guard.Record(os.Getpid()); guardErr != nil {
				fmt.Fprintf(stderr, "pfm internal launch: %v\n", errors.Join(guardErr, guard.Abort(), guard.Close()))
				return 1
			}
			if guardErr = guard.Close(); guardErr != nil {
				fmt.Fprintf(stderr, "pfm internal launch: %v\n", guardErr)
				return 1
			}
		}
		if err := LaunchExec(*realBinary, append([]string{*realBinary}, arguments...), environment); err != nil {
			fmt.Fprintf(stderr, "pfm internal launch: exec real Claude: %v\n", errors.Join(err, guard.Abort()))
			return 1
		}
		return 0
	}
	workingDir := *cwd
	if workingDir == "" {
		var err error
		workingDir, err = os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "pfm internal launch: resolve cwd: %v\n", err)
			return 1
		}
	}
	if !filepath.IsAbs(workingDir) || strings.ContainsRune(workingDir, '\x00') {
		fmt.Fprintln(stderr, "pfm internal launch: --cwd must be an absolute path")
		return 2
	}
	choice, err := launchBackend(ctx, *backend)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal launch: %v\n", err)
		return spawn.FailureCode(err)
	}
	primary := launchPrimaryAccount(runtime, stderr)
	configDir, accountID := launcherSeatAccount(runtime, primary, paths.OSEnv{})
	identity, resuming, continuing := action.LauncherIdentity(arguments)
	mode := workbench.New
	if resuming || continuing {
		mode = workbench.Resume
	}
	persona, personaWarnings, err := action.LaunchPersona(workingDir, runtime.Paths.Home, pfmengine.Claude, mode)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal launch: %v\n", err)
		return 1
	}
	launchnotice.Print(stderr, "pfm internal launch", personaWarnings)
	freshID := ""
	if identity == "" && !continuing {
		var idErr error
		freshID, idErr = claudelaunch.NewSessionID()
		if idErr != nil {
			fmt.Fprintf(stderr, "pfm internal launch: new session id: %v\n", idErr)
			return 1
		}
	}
	// A forked chat keeps its parent's pfm label as Claude's --name, so Remote
	// Control shows the name the picker shows. A fresh launch has none, and so
	// has a resume in place: it restores its own name from its transcript
	// (claudelaunch.Render gives it no --name).
	name := ""
	inPlace := resuming && !continuing
	if target := action.LauncherResumeTarget(arguments); target != "" && !inPlace {
		label, labelErr := store.SessionLabel(context.Background(), target, store.WithWarningWriter(stderr))
		if labelErr != nil {
			fmt.Fprintf(
				stderr,
				"pfm internal launch: resolve the label of session %s: %v — Claude names this chat itself\n",
				target, labelErr,
			)
		} else {
			name = label
		}
	}
	return launchTyped(ctx, choice, claudelaunch.Request{
		Purpose:    claudelaunch.PurposeLauncher,
		Home:       runtime.Paths.Home,
		Account:    accountID,
		Binary:     *realBinary,
		ConfigDir:  configDir,
		Args:       arguments,
		SessionID:  freshID,
		Name:       name,
		PromptFile: persona.Prompt,
		Effort:     persona.Effort,
		Model:      persona.Model,
		Envs:       persona.Envs,
		Settings:   persona.ClaudeSettings,
	}, workingDir, stdout, stderr, runtime, env, runner)
}
