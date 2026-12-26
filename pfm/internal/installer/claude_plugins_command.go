package installer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

// updateVerb is the update of a plugin, a marketplace and a submodule alike.
const updateVerb = "update"

// pluginCommandEnvironment is the inherited environment with CLAUDE_CONFIG_DIR
// set to dir and the login default's sentinel dropped: the child runs on the
// dir pfm chose, so nothing may read it as the inherited default.
func pluginCommandEnvironment(dir string) []string {
	inherited := deps.EnvironmentWith(claudeConfigDirEnv, dir)
	environment := make([]string, 0, len(inherited))
	for _, entry := range inherited {
		if !strings.HasPrefix(entry, claudelaunch.ConfigDirDefaultEnv+"=") {
			environment = append(environment, entry)
		}
	}
	return environment
}

// runClaudePluginCommand runs one `claude plugin` command under
// claudePluginCommandTimeout, timed on the installer's claudePluginTimer.
func (installer *engine) runClaudePluginCommand(ctx context.Context, argv []string, options deps.RunOptions) error {
	return runPluginCommandWithin(
		ctx, installer.claudePluginTimer, installer.processRunner(), argv, options, claudePluginCommandTimeout,
	)
}

// runPluginCommandWithin runs argv in its own process group under timeout,
// any failure an error naming the command, its exit code and its stderr. A nil
// timer is the real context timeout; a test hands its fake clock to fire it.
func runPluginCommandWithin(
	ctx context.Context,
	timer clock.Clock,
	runner deps.Runner,
	argv []string,
	options deps.RunOptions,
	timeout time.Duration,
) error {
	_, err := runPluginCommandOutput(ctx, timer, runner, argv, options, timeout)
	return err
}

// runPluginCommandOutput is runPluginCommandWithin handing back what the
// command printed, a failed one's included.
func runPluginCommandOutput(
	ctx context.Context,
	timer clock.Clock,
	runner deps.Runner,
	argv []string,
	options deps.RunOptions,
	timeout time.Duration,
) (deps.RunResult, error) {
	var cmdCtx context.Context
	var cancel context.CancelFunc
	if timer != nil {
		cmdCtx, cancel = clock.WithTimeout(ctx, timer, timeout)
	} else {
		cmdCtx, cancel = context.WithTimeout(ctx, clock.Bound(timeout))
	}
	defer cancel()
	options.ProcessGroup = true
	options.WaitDelay = claudePluginWaitDelay
	result, err := runner.Run(cmdCtx, argv, options)
	if cmdCtx.Err() != nil && (err != nil || result.ExitCode != 0) {
		if ctx.Err() != nil {
			return result, fmt.Errorf("%s: cancelled: %w", strings.Join(argv[1:], " "), ctx.Err())
		}
		return result, fmt.Errorf(
			"%s: timed out after %s: %w", strings.Join(argv[1:], " "), timeout, cmdCtx.Err(),
		)
	}
	if err != nil {
		return result, fmt.Errorf("%s: %w", strings.Join(argv[1:], " "), err)
	}
	if result.ExitCode != 0 {
		return result, fmt.Errorf(
			"%s: exit %d stderr=%q",
			strings.Join(argv[1:], " "),
			result.ExitCode,
			strings.TrimSpace(string(result.Stderr)),
		)
	}
	return result, nil
}

// claudePluginUpdate is the `claude plugin update` of id in one scope, with -y
// under accept, and the line a person runs for it.
func claudePluginUpdate(run *claudePluginRun, id, scope, dir string, accept bool) (argv []string, line string) {
	argv = []string{run.binary, claudePluginCommand, updateVerb, id, "--scope", scope}
	if accept {
		argv = append(argv, "-y")
	}
	line = fmt.Sprintf("%s=%s %s", claudeConfigDirEnv, run.dir, shellCommandLine(argv...))
	if dir != "" {
		line = "cd " + shellCommandLine(dir) + " && " + line
	}
	return argv, line
}

// updateClaudePluginEntries runs `claude plugin update {id} --scope {scope}
// -y` once per scope and project over entries, each through step, its line naming
// why(entry). Without accept it omits -y, so Claude Code refuses a declared
// command that changed, and a failure names the line a person runs to review it. It returns which (scope, dir) moved and every failure: an entry
// pfm cannot reach is one naming why(entry) and its repair, the rest still
// updated.
func (installer *engine) updateClaudePluginEntries(
	ctx context.Context,
	run *claudePluginRun,
	id string,
	entries []claudeplugin.Install,
	why func(claudeplugin.Install) string,
	step func(message string, action func() error) error,
	accept bool,
) (map[[2]string]bool, []error) {
	var failures []error
	moved := map[[2]string]bool{}
	for _, entry := range entries {
		dir, repair := claudePluginScopeDir(id, updateVerb, entry)
		if repair != "" {
			failures = append(failures, errors.New(why(entry)+" — "+repair))
			continue
		}
		key := [2]string{entry.Scope, dir}
		if _, seen := moved[key]; seen {
			continue
		}
		update, line := claudePluginUpdate(run, id, entry.Scope, dir, accept)
		err := step("run "+line+": "+why(entry), func() error {
			options := deps.RunOptions{Env: pluginCommandEnvironment(run.dir), Dir: dir}
			err := installer.runClaudePluginCommand(ctx, update, options)
			if err != nil && !accept {
				return fmt.Errorf("%w — review it in a terminal: run %s", err, line)
			}
			return err
		})
		moved[key] = err == nil
		if err != nil {
			failures = append(failures, err)
		}
	}
	return moved, failures
}
