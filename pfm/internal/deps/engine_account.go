package deps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"

	"github.com/rezzminator/professor/pfm/internal/engineaccount"
)

// EngineRunner is runner for an engine process (Claude Code, Codex, OpenCode): Run and Start pass
// argv, whose argv[0] is the engine's absolute path, through engineaccount.Argv, the door that
// starts it as the engine account, with the environment the child gets (this process's when the
// options set none). With no engine account active it starts argv as runner does.
func EngineRunner(runner Runner) Runner { return engineRunner{Runner: runner} }

type engineRunner struct{ Runner }

func (engine engineRunner) Run(ctx context.Context, argv []string, options RunOptions) (RunResult, error) {
	wrapped, err := engine.engineArgv(argv, options.Env)
	if err != nil {
		return RunResult{ExitCode: -1}, err
	}
	return engine.Runner.Run(ctx, wrapped, options)
}

func (engine engineRunner) Start(ctx context.Context, argv []string, options StartOptions) (Process, error) {
	wrapped, err := engine.engineArgv(argv, options.Env)
	if err != nil {
		return nil, err
	}
	if engineaccount.Wrapped(wrapped) {
		// The child is sudo, under its own name; the engine's argv[0] is its path.
		options.Argv0 = ""
	}
	return engine.Runner.Start(ctx, wrapped, options)
}

// engineArgv is argv through the door. A bare engine name (a config default) is resolved on
// this process's PATH first when the door wraps, since sudo would resolve it on its own
// secure_path; a name not found stays bare, and the door refuses it.
func (engine engineRunner) engineArgv(argv, env []string) ([]string, error) {
	if env == nil {
		env = os.Environ()
	}
	if len(argv) != 0 && engineaccount.Wraps() && !strings.Contains(argv[0], "/") {
		if path, err := engine.LookPath(argv[0]); err == nil {
			argv = append([]string{path}, argv[1:]...)
		}
	}
	return engineaccount.Argv(argv, env)
}

// accountSignalRunner runs the account's kill; a test points it at a FakeRunner.
var accountSignalRunner Runner = RealRunner{}

// SignalAsAccount sends sig to target, a pid or -pgid, as the engine account (engineaccount.KillArgv):
// the launching user may not signal the account's processes. A target already gone is an error
// wrapping syscall.ESRCH, as kill(2) reports one.
func SignalAsAccount(target int, sig syscall.Signal) error {
	argv, err := engineaccount.KillArgv(target, sig)
	if err != nil {
		return err
	}
	result, err := accountSignalRunner.Run(context.Background(), argv, RunOptions{})
	if err != nil {
		return fmt.Errorf("signal %d as the engine account: %w", target, err)
	}
	text := strings.TrimSpace(string(result.Stderr))
	switch {
	case result.ExitCode == 0:
		return nil
	case strings.Contains(text, "No such process"):
		return fmt.Errorf("signal %d as the engine account: %s: %w", target, text, syscall.ESRCH)
	}
	return fmt.Errorf("signal %d as the engine account: kill exited %d: %s", target, result.ExitCode, text)
}

// KillEngineGroup is process.KillGroup for a process EngineRunner started: when it is sudo, its
// group also holds the engine, whose uid the launching user may not signal, so the kill goes to
// the group as the account too. A group already gone is no error, nor is the launching user's
// EPERM on a group only the account's processes are left in once the account's kill reached it.
func KillEngineGroup(process Process) error {
	err := process.KillGroup()
	if !engineaccount.Wraps() {
		return err
	}
	relayErr := SignalAsAccount(-process.Pid(), syscall.SIGKILL)
	if errors.Is(relayErr, syscall.ESRCH) {
		relayErr = nil
	}
	if relayErr == nil && errors.Is(err, syscall.EPERM) {
		err = nil
	}
	return errors.Join(err, relayErr)
}
