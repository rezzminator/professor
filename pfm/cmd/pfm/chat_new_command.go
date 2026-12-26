package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/agentrole"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// runRun starts an unfocused chat through the selected backend, carrying the
// fleet's environment, account, cache, autonomy, and prompt policy.
func runRun(
	ctx context.Context,
	args []string,
	stdout, stderr io.Writer,
	runtime commandRuntime,
	env paths.Env,
	clk clock.Clock,
) (code int) {
	env = defaultEnv(env)
	clk = defaultClock(clk)
	flags := cli.NewFlagSet(
		"chat new",
		"usage: pfm chat new [--name NAME] [--engine cc|cx|ox] [--cwd DIR] "+
			"[--backend auto|tmux|herdr] [--account N] [--cache 1h|5m] [--model M] [--effort E] [--prompt-file PATH] [--agent-role ROLE] "+
			"[--harness-prompt PATH] [--await [--timeout SECS] [--settle SECS] [--progress]] [--attach] "+
			"[--switch] [prompt]",
		stderr,
	)
	name := flags.String("name", "", "chat label (optional in a workbench; seat: is reserved)")
	engine := flags.String("engine", "", "engine cc|claude, cx|codex, ox|opencode (OpenCode: herdr only)")
	backend := flags.String("backend", "", "birth backend: auto|tmux|herdr (default: chat.backend)")
	cwd := flags.String("cwd", "", "project directory (default: the current one)")
	account := flags.Int("account", 0, "Claude account (default: the primary one)")
	cache := flags.String("cache", "", "prompt cache for this launch: 1h or 5m")
	model := flags.String("model", "", "model the seat is born with")
	effort := flags.String("effort", "", "reasoning effort the seat is born with")
	promptFile := flags.String("prompt-file", "", "read the launch prompt from a file")
	role := flags.String("agent-role", "", "registered agent role carried by the seat's prompt channel")
	harnessPrompt := flags.String("harness-prompt", "", "claude only: system prompt file replacing the staged one")
	await := flags.Bool("await", false, "wait for the first answer and print it (the launch summary moves to stderr)")
	timeout := flags.Int("timeout", askTimeoutSeconds, "with --await: seconds to wait (0 waits forever)")
	settle := flags.Int("settle", askSettleSeconds, "with --await: seconds of quiet before an answer is finished")
	progress := flags.Bool("progress", false, "with --await: print the chat's turns to stderr while waiting")
	attach := flags.Bool("attach", false, "attach this terminal after launch")
	switchTo := flags.Bool("switch", false, "show the started chat as pfm chat switch does; this one keeps running")
	positional, parseCode, ok := cli.ParseFlagsAroundName(flags, name, args)
	if !ok {
		return parseCode
	}
	if err := naming.ValidateLabel(*name); err != nil {
		fmt.Fprintf(stderr, "pfm chat new: %v\n", err)
		return 2
	}
	if *backend != "" && *backend != spawn.BackendAuto && *backend != spawn.BackendTmux &&
		*backend != spawn.BackendHerdr {
		fmt.Fprintln(stderr, "pfm chat new: --backend must be auto, tmux or herdr")
		return 2
	}
	requestedBackend := *backend
	if requestedBackend == "" {
		requestedBackend = runtime.Config.Chat.Backend
	}
	birth, birthErr := pfmchat.BirthBackend(ctx, "cli.new", requestedBackend)
	if birthErr != nil {
		fmt.Fprintf(stderr, "pfm chat new: %v\n", birthErr)
		return spawn.FailureCode(birthErr)
	}
	if *timeout < 0 || *settle < 0 || (*attach && *await) || (*switchTo && (*attach || *await)) {
		flags.Usage()
		return 2
	}
	launch, stdout, stderr := holdForSwitch(*switchTo, stdout, stderr)
	defer func() { code = launch.finish(ctx, code, runtime) }()
	if *cache != "" && *cache != "1h" && *cache != "5m" {
		fmt.Fprintln(stderr, "pfm chat new: --cache must be 1h or 5m")
		return 2
	}
	var cache1H *bool
	if *cache != "" {
		choice := *cache == "1h"
		cache1H = &choice
	}
	resolved := runtime.Paths
	directory, err := runDir(resolved.ExpandHomeDir(*cwd))
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat new: %v\n", err)
		return 1
	}
	requestedEngine, _ := pfmengine.Parse(*engine)
	if *role != "" && requestedEngine == pfmengine.OpenCode {
		fmt.Fprintf(stderr, "pfm chat new: %v\n", agentrole.ValidateSeatPromptPolicy(requestedEngine, ""))
		return 2
	}
	fleetPrimary, err := fleet.PrimaryAccountOrImplicit(resolved, runtime.Config)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat new: %v; account %d stands in\n", err, fleetPrimary)
	}
	engineName, selectedAccount, err := resolveRunEngineAccount(*engine, *account, runtime.Config, fleetPrimary, env)
	if *engine == "" {
		bench, found, lookupErr := workbench.Nearest(directory)
		if lookupErr == nil && found && bench.Err == nil { // a failed lookup is reported by ForLaunch below
			// Prefer a configured planner, retaining the unplanned engine's own refusal.
			var unplanned pfmengine.ID
			unplannedAccount := 0
			picked, ok := workbench.PickEngine(bench, engineName, func(id pfmengine.ID) bool {
				_, candidate, accountErr := resolveRunEngineIDAccount(id, *account, runtime.Config, fleetPrimary)
				if accountErr != nil {
					return false
				}
				if id == pfmengine.OpenCode && birth.Backend != spawn.BackendHerdr {
					unplanned = id
					return false
				}
				if _, plannerErr := action.PlannerFor(id); plannerErr != nil {
					if unplanned == "" {
						unplanned, unplannedAccount = id, candidate
					}
					return false
				}
				selectedAccount = candidate
				return true
			})
			if !ok && unplanned != "" {
				picked, ok, selectedAccount = unplanned, true, unplannedAccount
			}
			if !ok {
				words := make([]string, len(bench.Engines))
				for i, id := range bench.Engines {
					words[i] = pfmengine.MustLookup(id).LongName
				}
				fmt.Fprintf(
					stderr,
					"pfm chat new: workbench %s enables %s, and this machine has no account for any of them\n",
					bench.Dir,
					strings.Join(words, ", "),
				)
				return 2
			}
			engineName, err = picked, nil
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat new: %v\n", err)
		return 2
	}
	unnamed := *switchTo && *name == ""
	if refused := unnamedRefusal(flags, positional); unnamed && refused != "" {
		fmt.Fprintf(stderr, "pfm chat new: --switch without --name takes no %s\n", refused)
		return 2
	}
	if engineName == pfmengine.OpenCode && !unnamed && birth.Backend != spawn.BackendHerdr {
		fmt.Fprintln(stderr, "pfm chat new: OpenCode does not support headless chat")
		return 2
	}
	poolName := *name == ""
	if poolName {
		auto, found, nameErr := pfmchat.ReserveWorkbenchName(ctx, directory, stderr, &runtime)
		if nameErr != nil {
			fmt.Fprintf(stderr, "pfm chat new: %v\n", nameErr)
			return 1
		}
		if !found && !unnamed {
			flags.Usage()
			return 2
		}
		if found {
			*name = auto.Name
			ctx = pfmchat.WithWorkbenchNameReservation(ctx, auto)
		}
	}
	defer pfmchat.ReleaseUnusedWorkbenchName(ctx, *name, stderr)
	persona, _, err := action.LaunchPersona(directory, resolved.Home, engineName, workbench.New)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat new: %v\n", err)
		return 2
	}
	harnessPath, harnessBody, err := agentrole.LoadHarnessPromptFor(engineName, *harnessPrompt)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat new: %v\n", err)
		return 2
	}
	terminal := chatrouter.FreshTerminal(birth, engineName)
	if *role != "" && harnessPath == "" && !persona.Applies() {
		policy := runtime.Config.EffectiveClaude(selectedAccount).SystemPrompt
		if policyErr := agentrole.ValidateSeatPromptPolicy(engineName, policy); policyErr != nil {
			fmt.Fprintf(stderr, "pfm chat new: %v\n", policyErr)
			return 2
		}
	}
	prompt, err := runPrompt(*promptFile, positional)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat new: %v\n", err)
		return 2
	}
	promptChannel := harnessPath
	seatStateWritten := false
	defer func() {
		if seatStateWritten {
			if removeErr := agentrole.RemoveSeatPrompt(resolved.SIDDir, terminal.Socket, ""); removeErr != nil {
				fmt.Fprintf(stderr, "pfm chat new: clean up unused seat prompt state: %v\n", removeErr)
			}
		}
	}()
	if *role != "" {
		seatPrompt, constitution, composeErr := agentrole.ResolveSeatPrompt(
			engineName, *role, directory, resolved.Home, harnessBody,
		)
		if composeErr != nil {
			fmt.Fprintf(stderr, "pfm chat new: %v\n", composeErr)
			return 2
		}
		seatPromptPath, pathErr := agentrole.SeatPromptPath(resolved.SIDDir, terminal.Socket, "")
		if pathErr != nil {
			fmt.Fprintf(stderr, "pfm chat new: %v\n", pathErr)
			return 2
		}
		if writeErr := agentrole.WriteSeatPrompt(resolved.SIDDir, terminal.Socket, "", seatPrompt); writeErr != nil {
			fmt.Fprintf(stderr, "pfm chat new: %v\n", writeErr)
			return 2
		}
		seatStateWritten = true
		if engineName == pfmengine.Claude {
			promptChannel = seatPromptPath
		} else {
			promptChannel = constitution
		}
	}
	seatStateWritten = seatStateWritten || harnessPath != ""
	if err := agentrole.WriteHarnessPromptRecord(resolved.SIDDir, terminal.Socket, "", harnessPath); err != nil {
		fmt.Fprintf(stderr, "pfm chat new: %v\n", err)
		return 2
	}
	request := chatrouter.NewRequest{
		LaunchInput: chatrouter.LaunchInput{
			Engine: engineName, Account: selectedAccount, Directory: directory, Name: *name, Automatic: poolName,
			Cache1H: cache1H, Model: *model, Effort: *effort, PromptChannel: promptChannel,
			Parent: parentChatID(ctx, env),
		},
		Terminal: terminal, Prompt: prompt, Await: *await && prompt != "", Timeout: *timeout, Settle: *settle,
		Attach: *attach, Clock: clk,
	}
	if *progress {
		request.Progress = stderr
	}
	born, err := chatVerbs(&runtime).New(ctx, request)
	launch.chat = born.ChatID
	if err = pfmchat.CommitWorkbenchLaunch(ctx, err == nil, *name, err); err != nil {
		fmt.Fprintf(stderr, "pfm chat new: %v\n", err)
		if usage := (chatrouter.UsageError{}); errors.As(err, &usage) {
			return 2
		}
		return 1
	}
	seatStateWritten = false // the live chat keeps its seat prompt state
	launchnotice.Print(stderr, "pfm chat new", born.Launch.Warnings)
	// With --await the reply owns stdout, so the launch summary steps aside:
	// `answer=$(pfm chat new --await …)` must be the answer and
	// nothing else.
	summary := stdout
	if *await {
		summary = stderr
	}
	printBorn(summary, engineName, *name, born)
	pfmchat.RecordVerb(context.Background(), "new", 0)
	if code = reportFirstTurn(born, *name, *await, time.Duration(*timeout)*time.Second, stdout, stderr); code != 0 {
		return code
	}
	if !*attach {
		return 0
	}
	launchnotice.Pause(stderr, "pfm chat new", born.Launch.Warnings)
	if line := born.Line(resolved); line != "" {
		if err := action.Dispatch(stdout, line); err != nil {
			fmt.Fprintf(stderr, "pfm chat new: attach: %v\n", err)
			return spawn.FailureCode(err) // a tmux client refused in a Herdr pane answers 10
		}
	}
	return 0
}

// reportFirstTurn prints what a launch's first turn came to, the answer of an awaited one on stdout, and is
// the launch's exit code.
func reportFirstTurn(
	born chatrouter.Born, name string, await bool, timeout time.Duration, stdout, stderr io.Writer,
) int {
	var refusal pfmchat.Refusal
	switch {
	case errors.As(born.TurnErr, &refusal):
		fmt.Fprintf(stderr, "pfm chat new: %s\n", refusal.Message)
		return refusal.Code
	case born.Turn.Error != "":
		message := fmt.Sprintf("%s's first turn ended on an API error (%s)", name, born.Turn.Error)
		if reply := strings.Join(strings.Fields(born.Turn.Answer), " "); reply != "" {
			message += ": " + reply
		}
		fmt.Fprintf(stderr, "pfm chat new: %s — the model server refused the prompt; attach it and look: "+
			"pfm chat open %q\n", message, name)
		return codeTurnError
	case await:
		return reportTurn(born.Turn, born.TurnErr, "run", name, timeout, false, stdout, stderr)
	case born.TurnErr != nil:
		fmt.Fprintf(stderr, "pfm chat new: %v\n", born.TurnErr)
		return 1
	}
	return 0
}

func resolveRunEngineAccount(
	requestedEngine string,
	requestedAccount int,
	machine pfmconfig.Config,
	primaryClaude int,
	envs ...paths.Env,
) (pfmengine.ID, int, error) {
	env := firstEnv(envs)
	engineInput := requestedEngine
	if strings.TrimSpace(engineInput) == "" {
		if caller, _ := resolve.CallerEnvironmentFrom(env).EngineSession(); caller != "" {
			return resolveRunEngineIDAccount(caller, requestedAccount, machine, primaryClaude)
		}
		defaultEngine, err := machine.DefaultEngine()
		if err != nil {
			return "", 0, err
		}
		return resolveRunEngineIDAccount(defaultEngine, requestedAccount, machine, primaryClaude)
	}
	id, err := pfmengine.Parse(engineInput)
	if err != nil {
		return "", 0, err
	}
	return resolveRunEngineIDAccount(id, requestedAccount, machine, primaryClaude)
}

func resolveRunEngineIDAccount(
	id pfmengine.ID,
	requestedAccount int,
	machine pfmconfig.Config,
	primaryClaude int,
) (pfmengine.ID, int, error) {
	account := requestedAccount
	switch id {
	case pfmengine.Claude:
		if account == 0 {
			account = primaryClaude
			if _, found := machine.Account(account); !found && len(machine.Accounts) != 0 {
				account = machine.Accounts[0].ID
			}
		}
		if _, found := machine.Account(account); !found {
			return "", 0, fmt.Errorf("requested Claude account %d is not in the configured roster", account)
		}
	case pfmengine.Codex:
		if account == 0 && len(machine.CodexAccounts) != 0 {
			account = machine.CodexAccounts[0].ID
		}
		if _, found := machine.CodexAccountByID(account); !found {
			return "", 0, fmt.Errorf("requested Codex account %d is not in the configured roster", account)
		}
	case pfmengine.OpenCode:
		if account == 0 && len(machine.OpenCodeAccounts) != 0 {
			account = machine.OpenCodeAccounts[0].ID
		}
		if _, found := machine.OpenCodeAccountByID(account); !found {
			return "", 0, fmt.Errorf("OpenCode account %d is not in the configured roster", account)
		}
	}
	return id, account, nil
}

func parentChatID(ctx context.Context, env paths.Env) string {
	if self, ok := pfmchat.ScopedSelf(ctx); ok {
		return self.ID
	}
	_, id := resolve.CallerEnvironmentFrom(env).EngineSession()
	return id
}

// runPrompt takes the launch prompt from a file or from the command line,
// never from both: an inline argument caps out around what a shell will carry,
// which is why --prompt-file exists, and silently preferring one over the
// other would make a truncated brief look delivered.
func runPrompt(path string, args []string) (string, error) {
	inline := strings.Join(args, " ")
	if path == "" {
		return inline, nil
	}
	if inline != "" {
		return "", errors.New("--prompt-file and an inline prompt are mutually exclusive")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read prompt file: %w", err)
	}
	prompt := strings.TrimRight(string(content), "\n")
	if strings.TrimSpace(prompt) == "" {
		return "", fmt.Errorf("prompt file %s is empty", path)
	}
	return prompt, nil
}

func runDir(requested string) (string, error) {
	directory := requested
	if directory == "" {
		current, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("read current directory: %w", err)
		}
		return current, nil
	}
	info, err := os.Stat(directory)
	if err != nil {
		return "", fmt.Errorf("project directory %s: %w", directory, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("project directory %s is not a directory", directory)
	}
	return directory, nil
}

// printBorn is a launch's summary: the engine, name and place of the chat, and how to attach to it.
func printBorn(stdout io.Writer, engine pfmengine.ID, name string, born chatrouter.Born) {
	if born.Seat.Backend == spawn.BackendHerdr {
		fmt.Fprintf(stdout, "%s\t%s\therdr\t%s\t%s\tstarting\n", engine, name, born.Seat.SocketPath, born.Seat.Pane)
		return
	}
	listing := "listed"
	if naming.LabelKilled(name) {
		listing = "killed by its " + naming.KillPrefix + " name"
	}
	socket := filepath.Base(born.Seat.SocketPath)
	fmt.Fprintf(stdout, "%s\t%s\t%s\tnamed\t%s\n", engine, name, socket, listing)
	fmt.Fprintf(stdout, "attach: tmux -L %s attach -t %s\n", socket, socket)
}
