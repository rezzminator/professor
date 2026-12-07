package action

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/engineaccount"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

type Purpose = claudelaunch.Purpose

const (
	PurposeInteractive = claudelaunch.PurposeInteractive
	PurposeResume      = claudelaunch.PurposeResume
	PurposeLauncher    = claudelaunch.PurposeLauncher
	PurposeQuery       = claudelaunch.PurposeQuery
)

// ClaudeSpawn prints or executes the launch returned by the registry.
type ClaudeSpawn struct {
	Purpose           Purpose
	Account           int
	Cache1H           *bool
	SessionID         string
	Resume            string
	Fork              bool
	Name              string
	RemoteControlName string
	Model             string
	Effort            string
	PromptFile        string
	Envs              map[string]string
	ClaudeSettings    map[string]any // the adopter settings' claude.settings (workbench.Persona.ClaudeSettings)
	Args              []string
	Home              string
	Machine           pfmconfig.Config
	Runner            deps.Runner

	binary            string
	explicitConfigDir string
	launchRunner      deps.Runner // Render's runner, never Runner: non-nil bypasses the login PATH cache
}

func (spawn ClaudeSpawn) request() claudelaunch.Request {
	return claudelaunch.Request{
		Purpose: spawn.Purpose, Account: spawn.Account, Cache1H: spawn.Cache1H,
		SessionID: spawn.SessionID, Resume: spawn.Resume, Fork: spawn.Fork,
		Name: spawn.Name, RemoteControlName: spawn.RemoteControlName, Model: spawn.Model, Effort: spawn.Effort,
		PromptFile: spawn.PromptFile, Envs: spawn.Envs, Settings: spawn.ClaudeSettings, Args: spawn.Args,
		Home: spawn.Home, Binary: spawn.binary, ConfigDir: spawn.explicitConfigDir, Runner: spawn.launchRunner,
	}
}

// PromptWarning is the verdict on whether this launch carries the system
// prompt file it should: empty when it does, else why not. A surface that
// starts the chat prints it, since the launch goes ahead without the prompt.
func (spawn ClaudeSpawn) PromptWarning() string {
	return claudelaunch.PromptWarning(spawn.request(), spawn.Machine)
}

// warnings is PromptWarning as the list the plans carry.
func (spawn ClaudeSpawn) warnings() []string {
	if warning := spawn.PromptWarning(); warning != "" {
		return []string{warning}
	}
	return nil
}

func (spawn ClaudeSpawn) render() (claudelaunch.Launch, error) {
	if spawn.Purpose < PurposeInteractive || spawn.Purpose > PurposeQuery {
		return claudelaunch.Launch{}, fmt.Errorf("claude spawn: unknown purpose %d", spawn.Purpose)
	}
	// spawn.Name is no NUL candidate: Render strips control runes from it
	// (naming.LaunchName), so a label read from a transcript never fails a resume.
	values := []string{
		spawn.Home, spawn.Model, spawn.Effort, spawn.binary,
		spawn.explicitConfigDir, spawn.SessionID, spawn.Resume, spawn.PromptFile,
	}
	values = append(values, spawn.Args...)
	if hasNUL(values...) {
		return claudelaunch.Launch{}, errors.New("claude spawn values cannot contain NUL")
	}
	return claudelaunch.Render(spawn.request(), spawn.Machine)
}

func (spawn ClaudeSpawn) ShellCommand() (string, error) {
	launch, err := spawn.render()
	if err != nil {
		return "", err
	}
	var command strings.Builder
	command.WriteString(envStripWords(launch.Unset))
	env, pathWords := launch.PaneEnv()
	writeAssignments(&command, env)
	command.WriteString(pathWords)
	words := append(append(append([]string(nil), launch.Wrapper...), launch.Binary), launch.Argv...)
	if len(launch.Wrapper) == 0 { // the cost launcher passes the engine account door at its exec
		command.WriteString(engineaccount.ShellWords())
	}
	for _, word := range words {
		command.WriteByte(' ')
		command.WriteString(cmdparse.Quote(word))
	}
	return command.String(), nil
}

// ProcessCommand keeps the direct callers' stdio and directory controls.
type ProcessCommand struct {
	ctx    context.Context
	runner deps.Runner
	Path   string
	Args   []string
	Env    []string
	Dir    string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

func (spawn ClaudeSpawn) Command(ctx context.Context) (*ProcessCommand, error) {
	launch, err := spawn.render()
	if err != nil {
		return nil, err
	}
	path, err := spawn.runner().LookPath(launch.Binary)
	if err != nil {
		return nil, fmt.Errorf("resolve Claude binary %q: %w", launch.Binary, err)
	}
	args := append(append(append([]string{}, launch.Wrapper...), path), launch.Argv...)
	env := claudelaunch.RunEnvironment(os.Environ(), launch)
	if len(launch.Wrapper) != 0 {
		path = launch.Wrapper[0] // the cost launcher passes the engine account door at its exec
	} else if path, args, err = gather.WrapEngineStart(path, args, env); err != nil {
		return nil, err
	}
	return &ProcessCommand{ctx: ctx, runner: spawn.runner(), Path: path, Args: args, Env: env}, nil
}

func (spawn ClaudeSpawn) runner() deps.Runner {
	if spawn.Runner != nil {
		return spawn.Runner
	}
	return obs.Runner(deps.RealRunner{})
}

func (command *ProcessCommand) start(stdout, stderr io.Writer) (deps.Process, error) {
	guard, err := gather.AcquireAccountGuard(claudelaunch.ConfigDirFromEnv(command.Env), true)
	if err != nil {
		return nil, err
	}
	process, startErr := command.runner.Start(command.ctx, command.Args, deps.StartOptions{
		Env: command.Env, Dir: command.Dir, Stdin: command.Stdin, Stdout: stdout, Stderr: stderr, ProcessGroup: true,
	})
	if startErr != nil {
		return nil, errors.Join(startErr, guard.Abort(), guard.Close())
	}
	if err := guard.Record(process.Pid()); err != nil {
		killErr := deps.KillEngineGroup(process)
		if killErr == nil {
			waitErr := process.Wait()
			return nil, errors.Join(err, waitErr, guard.Abort(), guard.Close())
		}
		return nil, errors.Join(err, killErr, guard.Close())
	}
	if err := guard.Close(); err != nil {
		return nil, err
	}
	return accountClaimProcess{Process: process, guard: guard}, nil
}

type accountClaimProcess struct {
	deps.Process
	guard *gather.AccountGuard
}

func (process accountClaimProcess) Wait() error {
	return errors.Join(process.Process.Wait(), process.guard.Abort())
}

func (command *ProcessCommand) Run() error {
	process, err := command.start(command.Stdout, command.Stderr)
	if err != nil {
		return err
	}
	return process.Wait()
}

func (command *ProcessCommand) Output() ([]byte, error) {
	if command.Stdout != nil {
		return nil, errors.New("action: ProcessCommand.Output called with Stdout already set")
	}
	var output bytes.Buffer
	process, err := command.start(&output, command.Stderr)
	if err != nil {
		return nil, err
	}
	if err := process.Wait(); err != nil {
		return output.Bytes(), err
	}
	return output.Bytes(), nil
}

func (spawn ClaudeSpawn) Environment(environ []string) ([]string, error) {
	launch, err := spawn.render()
	if err != nil {
		return nil, err
	}
	return claudelaunch.RunEnvironment(environ, launch), nil
}

func writeAssignments(command *strings.Builder, assignments []string) {
	for _, assignment := range assignments {
		name, value, _ := strings.Cut(assignment, "=")
		command.WriteByte(' ')
		command.WriteString(name)
		command.WriteByte('=')
		command.WriteString(cmdparse.Quote(value))
	}
}

// SeatRun retains the canonical engine recipe, not the tmux launch wrapper.
func (spawn ClaudeSpawn) SeatRun(cwd string) (fleetdb.SeatRun, error) {
	launch, err := spawn.render()
	if err != nil {
		return fleetdb.SeatRun{}, err
	}
	return fleetdb.SeatRun{
		Binary:     launch.Binary,
		Args:       append([]string(nil), launch.Argv...),
		CWD:        cwd,
		CostLedger: spawn.Machine.EffectiveClaude(spawn.Account).CostLedger,
	}.WithEnvDelta(launch.Recipe(os.Environ())), nil
}

func hasNUL(values ...string) bool {
	for _, value := range values {
		if strings.IndexByte(value, 0) >= 0 {
			return true
		}
	}
	return false
}

func claudePersonaSpawn(
	purpose Purpose, home string, account int, cache1H bool,
	machine pfmconfig.Config, persona workbench.Persona, name string, args ...string,
) ClaudeSpawn {
	return ClaudeSpawn{
		Purpose: purpose, Home: home, Account: account, Cache1H: &cache1H,
		Machine: machine, Name: name, Args: args,
		PromptFile: persona.Prompt, Effort: persona.Effort, Model: persona.Model, Envs: persona.Envs,
		ClaudeSettings: persona.ClaudeSettings,
	}
}
