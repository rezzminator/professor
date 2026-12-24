package doctor

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	goruntime "runtime"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

// AgentToolsCheckOverride, set by a test binary whose doctor runs over the real
// runner, answers the agent-tools check in place of the host's tools, which the
// test does not choose; nil checks them.
var AgentToolsCheckOverride func(stdout io.Writer, tools []config.AgentTool) (warnings int)

// printAgentToolsDoctor is checkAgentTools on this platform, over the PATH a
// Claude chat launched from dependencies.Env gets: its PATH with the login shell's
// missing folders merged in, as the launch merges them.
func printAgentToolsDoctor(
	ctx context.Context, stdout io.Writer, filter warningFilter, machine config.Doctor, dependencies Dependencies,
) int {
	if AgentToolsCheckOverride != nil {
		return AgentToolsCheckOverride(stdout, machine.EffectiveAgentTools())
	}
	launchPATH, loginAdded := claudelaunch.LaunchPATH(dependencies.Env.Lookup, dependencies.Runner)
	return checkAgentTools(
		ctx, stdout, filter, machine.EffectiveAgentTools(), launchPATH, loginAdded, goruntime.GOOS, dependencies.Runner,
	)
}

// checkAgentTools checks each doctor.agentTools tool on launchPATH, the
// PATH a launched Claude chat gets (claudelaunch.LaunchPATH), never pfm's own
// alone: the deps probe finds it there and reads its version, then its probe
// arguments must run and exit 0. A healthy tool is one ok row with its version
// and path; any other is an agent-tool warning naming what agents lose and the
// install line for goos. A warning, never a failure: agents degrade, pfm works.
func checkAgentTools(
	ctx context.Context,
	stdout io.Writer,
	filter warningFilter,
	tools []config.AgentTool,
	launchPATH string,
	loginAdded []string,
	goos string,
	runner deps.Runner,
) (warnings int) {
	fmt.Fprintf(stdout, "doctor: agent-tools checked on a chat's launch PATH (%d folders, %d from the login shell)\n",
		len(filepath.SplitList(launchPATH)), len(loginAdded))
	if len(tools) == 0 {
		fmt.Fprintln(stdout, "doctor: agent-tools none configured (doctor.agentTools is empty)")
		return 0
	}
	entries := make([]deps.Entry, 0, len(tools))
	for _, tool := range tools {
		entries = append(entries, deps.Entry{
			Name:        tool.Command,
			Command:     tool.Command,
			Purpose:     tool.Breaks,
			VersionArgs: tool.VersionArguments(),
			MinVersion:  tool.MinVersion,
			Parse:       deps.EmbeddedVersion,
			InstallHint: tool.Install[goos],
		})
	}
	results := deps.Probe(ctx, entries, deps.ProbeOptions{
		GOOS:   goos,
		Runner: runner,
		LookPath: func(name string) (string, error) {
			return deps.LookPathIn(runner, name, launchPATH)
		},
	})
	for index := range results {
		result, tool := &results[index], tools[index]
		row := "doctor: agent-tool " + tool.Command
		var problem string
		switch result.State {
		case deps.StateOK:
			problem = agentToolProbe(ctx, runner, result.Path, tool.Probe)
			if problem == "" {
				fmt.Fprintf(stdout, "%s ok %s %s\n", row, result.Version, result.Path)
				continue
			}
			problem = fmt.Sprintf("%s %s %s", result.Path, result.Version, problem)
		case deps.StateMissing:
			problem = "missing on a chat's PATH"
		default:
			// Found but not shown to serve: broken, timed out or cancelled.
			problem = fmt.Sprintf("%s %s: %s", result.Path, result.State, result.Error)
		}
		install := "install: " + result.Entry.InstallHint
		if result.Entry.InstallHint == "" {
			install = "no " + goos + " install line in doctor.agentTools"
		}
		warnings += filter.warn(
			stdout, warnAgentTool, fmt.Sprintf("%s WARN %s — breaks %s", row, problem, tool.Breaks), install,
		)
	}
	return warnings
}

// agentToolProbeTimeout bounds one probe run: deps.ProbeTimeout.
var agentToolProbeTimeout = deps.ProbeTimeout

// agentToolProbe runs path with probe's arguments, bounded by agentToolProbeTimeout:
// "" when it exits 0 (or there is no probe), else what went wrong: that it did not
// finish in time, or the last line of its output when it exited non-zero (Python's
// ModuleNotFoundError).
func agentToolProbe(ctx context.Context, runner deps.Runner, path string, probe []string) string {
	if len(probe) == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, clock.Bound(agentToolProbeTimeout))
	defer cancel()
	result, err := runner.Run(ctx, append([]string{path}, probe...), deps.RunOptions{})
	argv := strings.Join(probe, " ")
	if err != nil {
		return fmt.Sprintf("probe %q could not run: %v", argv, err)
	}
	// A run its deadline killed answers exit -1 with no error (deps.RealRunner.Run).
	if ctxErr := ctx.Err(); result.ExitCode != 0 && ctxErr != nil {
		return fmt.Sprintf("probe %q did not finish: %v", argv, ctxErr)
	}
	if result.ExitCode != 0 {
		output := strings.TrimSpace(string(result.Stderr) + "\n" + string(result.Stdout))
		last := output[strings.LastIndex(output, "\n")+1:]
		return fmt.Sprintf("probe %q exited %d: %s", argv, result.ExitCode, strings.TrimSpace(last))
	}
	return ""
}
