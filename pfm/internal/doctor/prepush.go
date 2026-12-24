package doctor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const (
	expectedHooksPath = ".githooks"
	brokenState       = "broken"
	unreadableState   = "unreadable"
)

type PrePushGate struct {
	Repository string
	Actual     string
	State      string
	Error      error
}

// PrePushGateProbeOverride keeps command-package tests independent of the
// checkout that runs them. Production leaves it nil; the dedicated pre-push
// tests clear the test default and exercise inspectPrePushGateWithRunner end to end.
var PrePushGateProbeOverride func(context.Context) PrePushGate

// printPrePushDoctor prints the clone's gate row, then one row per plugin checkout.
func printPrePushDoctor(
	ctx context.Context, stdout io.Writer, home string, config pfmconfig.Config, runner deps.Runner,
) int {
	return printPrePushDoctorWithRunner(
		ctx,
		stdout,
		runner,
	) + printPluginPrePushDoctor(
		ctx,
		stdout,
		home,
		config,
		runner,
	)
}

func printPrePushDoctorWithRunner(ctx context.Context, stdout io.Writer, runner deps.Runner) int {
	var gate PrePushGate
	if PrePushGateProbeOverride != nil {
		gate = PrePushGateProbeOverride(ctx)
	} else {
		gate = inspectPrePushGateWithRunner(ctx, runner)
	}
	switch gate.State {
	case "outside-repository":
		fmt.Fprintln(stdout, "doctor: pre-push gate=not-applicable outside-repository")
		return 0
	case "not-configured":
		fmt.Fprintln(stdout, "doctor: pre-push gate=not-configured hook=.githooks/pre-push ABSENT")
		return 0
	case StateUnavailable:
		fmt.Fprintf(stdout, "doctor: pre-push gate=unavailable dependency=git error=%v\n", gate.Error)
		return 0
	case "armed":
		fmt.Fprintf(stdout, "doctor: pre-push gate=armed core.hooksPath=%s\n", gate.Actual)
		return 0
	case "unwired":
		actual := gate.Actual
		if actual == "" {
			actual = "(unset)"
		}
		fmt.Fprintf(
			stdout,
			"doctor: pre-push gate=UNWIRED expected=%s actual=%s — run git config core.hooksPath %s\n",
			expectedHooksPath,
			actual,
			expectedHooksPath,
		)
		return 1
	case brokenState:
		fmt.Fprintf(stdout, "doctor: pre-push gate=BROKEN core.hooksPath=%s error=%v\n", gate.Actual, gate.Error)
		return 1
	default:
		fmt.Fprintf(stdout, "doctor: pre-push gate=UNREADABLE error=%v\n", gate.Error)
		return 1
	}
}

// printPluginPrePushDoctor prints one pre-push row per plugin checkout of the
// clone, on a checkout host only (a release host wires none, so claims none):
// armed, unwired, foreign or unresolved, the states install's step reads
// through the same installer.InspectPluginPrePush. It returns the warnings.
func printPluginPrePushDoctor(
	ctx context.Context, stdout io.Writer, home string, config pfmconfig.Config, runner deps.Runner,
) int {
	if !config.Claude.PluginsFromCheckout() {
		return 0
	}
	clone, err := paths.GlobalSourceRepo(home)
	if err != nil {
		fmt.Fprintf(stdout, "doctor: pre-push gate plugins=UNREADABLE error=resolve source clone: %v\n", err)
		return 1
	}
	if installer.PluginPrePushFenced(clone) {
		return 0 // install wires none on a fenced clone, so no row can clear
	}
	gates, err := installer.InspectPluginPrePush(ctx, runner, clone)
	if err != nil {
		fmt.Fprintf(stdout, "doctor: pre-push gate plugins=UNREADABLE error=%v\n", err)
		return 1
	}
	warnings := 0
	for _, gate := range gates {
		if ignoredPlugins(config.Doctor.IgnorePlugins).has(gate.Name) {
			continue
		}
		switch gate.State {
		case installer.PluginGateArmed:
			fmt.Fprintf(stdout, "doctor: pre-push gate=armed plugin=%s hook=%s\n", gate.Name, gate.Hook)
		case installer.PluginGateForeign:
			fmt.Fprintf(stdout, "doctor: pre-push gate=foreign plugin=%s %s — left as it is\n", gate.Name, gate.Detail)
		case installer.PluginGateUnwired:
			warnings++
			fmt.Fprintf(
				stdout,
				"doctor: pre-push gate=UNWIRED plugin=%s %s — run pfm install --yes\n",
				gate.Name,
				gate.Detail,
			)
		default:
			warnings++
			fmt.Fprintf(stdout, "doctor: pre-push gate=UNREADABLE plugin=%s error=%s\n", gate.Name, gate.Detail)
		}
	}
	return warnings
}

func inspectPrePushGateWithRunner(ctx context.Context, runner deps.Runner) PrePushGate {
	cwd, err := os.Getwd()
	if err != nil {
		return PrePushGate{State: unreadableState, Error: fmt.Errorf("resolve working directory: %w", err)}
	}
	repositoryResult, err := runner.Run(
		ctx,
		[]string{"git", "-C", cwd, "rev-parse", "--show-toplevel"},
		deps.RunOptions{},
	)
	if err != nil || repositoryResult.ExitCode != 0 {
		if errors.Is(err, exec.ErrNotFound) {
			return PrePushGate{State: StateUnavailable, Error: err}
		}
		message := strings.TrimSpace(string(repositoryResult.Stdout) + string(repositoryResult.Stderr))
		if strings.Contains(strings.ToLower(message), "not a git repository") {
			return PrePushGate{State: "outside-repository"}
		}
		if err == nil {
			err = fmt.Errorf("git rev-parse exited %d", repositoryResult.ExitCode)
		}
		return PrePushGate{State: unreadableState, Error: fmt.Errorf("resolve repository: %w: %s", err, message)}
	}
	repository := filepath.Clean(strings.TrimSpace(string(repositoryResult.Stdout)))
	hook := filepath.Join(repository, expectedHooksPath, "pre-push")
	hookInfo, hookErr := os.Stat(hook)

	configResult, configErr := runner.Run(
		ctx,
		[]string{"git", "-C", repository, "config", "--get", "core.hooksPath"},
		deps.RunOptions{},
	)
	actual := strings.TrimSpace(string(configResult.Stdout))
	if configErr != nil || configResult.ExitCode != 0 {
		if configErr != nil || configResult.ExitCode != 1 || actual != "" {
			return PrePushGate{
				Repository: repository,
				State:      unreadableState,
				Error:      hooksPathReadError(configResult, configErr),
			}
		}
	}

	if errors.Is(hookErr, os.ErrNotExist) && actual == "" {
		return PrePushGate{Repository: repository, State: "not-configured"}
	}
	if hookErr != nil {
		return PrePushGate{
			Repository: repository,
			Actual:     actual,
			State:      brokenState,
			Error:      fmt.Errorf("inspect %s: %w", hook, hookErr),
		}
	}
	if !hookInfo.Mode().IsRegular() || hookInfo.Mode().Perm()&0o111 == 0 {
		return PrePushGate{
			Repository: repository,
			Actual:     actual,
			State:      brokenState,
			Error:      fmt.Errorf("%s is not an executable regular file", hook),
		}
	}

	if !installer.PrePushGateArmed(repository, actual) {
		return PrePushGate{Repository: repository, Actual: actual, State: "unwired"}
	}
	return PrePushGate{Repository: repository, Actual: actual, State: "armed"}
}

// hooksPathReadError names a failed core.hooksPath read: the Run error when
// git never ran to an exit, otherwise the exit code and git's own words.
func hooksPathReadError(result deps.RunResult, runErr error) error {
	if runErr != nil {
		return fmt.Errorf("read core.hooksPath: %w", runErr)
	}
	detail := strings.TrimSpace(string(result.Stderr))
	if detail == "" {
		detail = strings.TrimSpace(string(result.Stdout))
	}
	return fmt.Errorf("read core.hooksPath: exit %d: %s", result.ExitCode, detail)
}
