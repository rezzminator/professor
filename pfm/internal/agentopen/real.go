package agentopen

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// ExecCommands is the production command boundary. Every Claude invocation it
// makes is built by action.ClaudeSpawn — the one spawn door — so the hygiene
// strip, the autonomy posture and the system-prompt injection are the fleet's
// single copies rather than a private restatement that drifts.
type ExecCommands struct {
	Home    string
	Machine config.Config
	Stdout  io.Writer
	Stderr  io.Writer
	// Runner starts the Claude child; nil is the real process table.
	Runner deps.Runner
	// Verbs starts a resumed chat, and Exec replaces this process with what shows it (syscall.Exec).
	Verbs chatrouter.Verbs
	Exec  func(path string, argv, env []string) error
}

// accountFor names the account that owns one config directory. The registry
// query and the resume both address ONE account's directory, and that account
// carries the prompt and autonomy policy the launch must use — so a directory
// that matches no account is an error, never a silent fall back to the primary
// seat's policy under another seat's config dir.
func (commands ExecCommands) accountFor(configDir string) (int, error) {
	for _, account := range commands.Machine.Accounts {
		if configDir != "" && filepath.Clean(account.ConfigDir) == filepath.Clean(configDir) {
			return account.ID, nil
		}
	}
	return 0, fmt.Errorf("config directory %q belongs to no configured Claude account", configDir)
}

func (commands ExecCommands) command(
	ctx context.Context,
	purpose action.Purpose,
	configDir string,
	cache1H bool,
	args ...string,
) (*action.ProcessCommand, error) {
	account, err := commands.accountFor(configDir)
	if err != nil {
		return nil, err
	}
	var cache *bool
	if purpose != action.PurposeQuery {
		cache = &cache1H
	}
	command, err := action.ClaudeSpawn{
		Purpose: purpose,
		Account: account,
		Cache1H: cache,
		Args:    args,
		Home:    commands.Home,
		Machine: commands.Machine,
		Runner:  commands.Runner,
	}.Command(ctx)
	if err != nil {
		return nil, err
	}
	command.Stdout, command.Stderr = commands.Stdout, commands.Stderr
	return command, nil
}

func (commands ExecCommands) QueryAgents(ctx context.Context, configName string) ([]byte, error) {
	command, err := commands.command(ctx, action.PurposeQuery, configName, false, "agents", "--json")
	if err != nil {
		return nil, fmt.Errorf("query agents: %w", err)
	}
	// Output captures stdout for the registry parser; diagnostics still flow to
	// the caller's stderr through command.Stderr.
	command.Stdout = nil
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("query agents: %w", err)
	}
	return output, nil
}

// Resume starts the agent's conversation as a chat in this terminal, or in a tab of its own where this one
// cannot hold it. It returns on failure, and once a chat in a tab has started.
func (commands ExecCommands) Resume(ctx context.Context, configName, cwd, id string, cache1H bool) error {
	const verb = "pfm internal agent-open"
	persona, warnings, err := action.LaunchPersona(cwd, commands.Home, pfmengine.Claude, workbench.Resume)
	if err != nil {
		return fmt.Errorf("resume agent session: %w", err)
	}
	account, err := commands.accountFor(configName)
	if err != nil {
		return fmt.Errorf("resume agent session: %w", err)
	}
	// No name: the resumed session restores its own from its transcript.
	request := claudelaunch.Request{
		Purpose: claudelaunch.PurposeResume, Home: commands.Home, Account: account, Cache1H: &cache1H,
		Args: action.ResumeArgs(id), Dir: cwd, Runner: commands.Runner,
		PromptFile: persona.Prompt, Effort: persona.Effort, Model: persona.Model, Envs: persona.Envs,
		Settings: persona.ClaudeSettings,
	}
	launch, err := claudelaunch.Render(request, commands.Machine)
	if err != nil {
		return fmt.Errorf("resume agent session: %w", err)
	}
	if warning := claudelaunch.PromptWarning(request, commands.Machine); warning != "" {
		warnings = append(warnings, warning)
	}
	launchnotice.Hold(commands.Stderr, verb, warnings)
	choice, err := chat.BirthBackend(ctx, "picker", commands.Machine.Chat.Backend)
	if err != nil {
		return fmt.Errorf("resume agent session: %w", err)
	}
	set, unset := launch.Recipe(os.Environ())
	command, err := commands.Verbs.Typed(ctx, chatrouter.TypedRequest{
		Terminal: chatrouter.FreshTerminal(choice, pfmengine.Claude),
		Recipe: chatrouter.SeatRecipe{
			Engine: pfmengine.Claude, Binary: launch.Binary, Unset: unset,
			CostLedger: commands.Machine.EffectiveClaude(account).CostLedger,
		},
		Directory: cwd, Home: configName, Env: set, Args: launch.Own, Words: launch.Typed, Session: id, Focus: true,
	})
	if err != nil || command == nil {
		return err
	}
	if err := commands.Exec(command.Argv[0], command.Argv, command.Env); err != nil {
		return fmt.Errorf("resume agent session: %w", err)
	}
	return nil
}

// View makes this process Claude Code's own view of the agents in cwd.
func (commands ExecCommands) View(ctx context.Context, configName, cwd string) error {
	if err := commands.become(ctx, configName, "agents", "--cwd", cwd); err != nil {
		return fmt.Errorf("open agent view: %w", err)
	}
	return nil
}

// Attach makes this process Claude Code's own view of one running background agent, which runs on when it is left.
func (commands ExecCommands) Attach(ctx context.Context, configName, shortID string) error {
	if err := commands.become(ctx, configName, "attach", shortID); err != nil {
		return fmt.Errorf("attach background agent: %w", err)
	}
	return nil
}

// become replaces this process with claude run on args under configName's account.
func (commands ExecCommands) become(ctx context.Context, configName string, args ...string) error {
	command, err := commands.command(ctx, action.PurposeQuery, configName, false, args...)
	if err != nil {
		return err
	}
	return commands.Exec(command.Path, command.Args, command.Env)
}

type RealProcesses struct{ Root string }

func (processes RealProcesses) Processes(ctx context.Context, matches func(argv []string) bool) ([]Process, error) {
	rows, err := (action.RealProcesses{Root: processes.Root}).Processes(ctx, matches)
	if err != nil {
		return nil, err
	}
	result := make([]Process, 0, len(rows))
	for _, row := range rows {
		result = append(result, Process{PID: row.PID, Argv: row.Argv})
	}
	return result, nil
}

// Alive asks the one pid probe (gather.ProcessAlive); a probe that could not
// tell counts as alive, so nothing resumes over a process that may still run.
func (RealProcesses) Alive(pid int) bool {
	alive, err := gather.ProcessAlive(pid)
	return alive || err != nil && pid > 0
}

func (processes RealProcesses) ParentComm(pid int) string {
	proc := gather.NewProcFS(processes.Root)
	stat, err := proc.Stat(pid)
	if err != nil || stat.ParentPID <= 0 {
		return unknownState
	}
	argv, err := proc.Cmdline(stat.ParentPID)
	if err != nil || len(argv) == 0 {
		return unknownState
	}
	return filepath.Base(argv[0])
}
