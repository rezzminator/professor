package doctor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/installer"
)

// runPluginDoctor runs doctor's {root}/libexec/doctor --since {since} in its
// root, with HOME, CLAUDE_PLUGIN_ROOT, CLAUDE_CONFIG_DIR, its config dir's
// settings env (PLUGIN_LOG_DIR among it, unset when unset) and
// pluginDoctorPassEnv, and
// returns the lines to fold: each stdout line in the contract's grammar,
// control characters escaped, blank lines skipped, then a FAIL doctor line for
// what broke the run — a kill at pluginDoctorTimeout, an exit other than 0, no
// line at all, or a line outside the grammar — naming the cause and the stderr
// tail. A missing or non-executable doctor is a WARN line: the copy predates
// plugin doctors, and claude plugin update brings one.
func runPluginDoctor(ctx context.Context, host pluginDoctorHost, doctor pluginDoctor) []string {
	path := filepath.Join(doctor.root, "libexec", "doctor")
	update := "claude plugin update " + doctor.name + "@" + pfmconfig.ProfessorMarketplace
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return []string{
			"WARN doctor: the plugin ships no doctor at " + path + ", so the copy predates plugin doctors — fix: " + update,
		}
	case err != nil:
		return []string{"FAIL doctor: could not inspect " + installer.EscapeControl(err.Error())}
	case !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0:
		return []string{"WARN doctor: " + path + " is not an executable file — fix: " + update}
	}
	env := []string{
		"HOME=" + host.home, "CLAUDE_PLUGIN_ROOT=" + doctor.root, "CLAUDE_CONFIG_DIR=" + doctor.configDir,
	}
	env = append(env, doctor.settingsEnv...)
	for _, name := range pluginDoctorPassEnv {
		setBySettings := func(pair string) bool { return strings.HasPrefix(pair, name+"=") }
		if slices.ContainsFunc(doctor.settingsEnv, setBySettings) {
			continue
		}
		if value, ok := host.env.Lookup(name); ok {
			env = append(env, name+"="+value)
		}
	}
	runCtx, cancel := pluginDoctorContext(ctx)
	defer cancel()
	result, err := host.runner.Run(runCtx, []string{path, "--since", doctor.since}, deps.RunOptions{
		Env: env, Dir: doctor.root, ProcessGroup: true, WaitDelay: pluginDoctorWaitDelay,
		OutputLimit: pluginDoctorOutputLimit,
	})
	tail := pluginDoctorStderrTail(result.Stderr)
	switch {
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		return []string{fmt.Sprintf("FAIL doctor: killed after %s without finishing; %s", pluginDoctorTimeout, tail)}
	case result.ExitCode == -1 && err == nil:
		return []string{fmt.Sprintf("FAIL doctor: %s ended by a signal before it finished; %s", path, tail)}
	case result.ExitCode == -1:
		return []string{fmt.Sprintf("FAIL doctor: could not run %s: %s; %s",
			path, installer.EscapeControl(fmt.Sprint(err)), tail)}
	case result.ExitCode == 2:
		return []string{"FAIL doctor: broke (exit 2); " + tail}
	case result.ExitCode != 0:
		return []string{
			fmt.Sprintf("FAIL doctor: exited %d, which the contract does not allow; %s", result.ExitCode, tail),
		}
	}
	var lines, outside []string
	for _, line := range strings.Split(strings.TrimSuffix(string(result.Stdout), "\n"), "\n") {
		switch {
		case strings.TrimSpace(line) == "":
		case pluginDoctorLine.MatchString(line):
			lines = append(lines, installer.EscapeControl(line))
		default:
			outside = append(outside, line)
		}
	}
	switch {
	case len(outside) != 0:
		first := []rune(outside[0])
		if len(first) > 200 {
			first = append(first[:200], '…')
		}
		lines = append(lines, fmt.Sprintf("FAIL doctor: %d stdout line(s) outside the contract's grammar, first %q; %s",
			len(outside), string(first), tail))
	case len(lines) == 0:
		lines = append(lines, "FAIL doctor: printed no check line; "+tail)
	}
	return lines
}

// pluginDoctorStderrTail is the last three non-blank lines of a doctor's
// stderr, joined, cut to their last 300 characters and control-escaped.
func pluginDoctorStderrTail(stderr []byte) string {
	var lines []string
	for _, line := range strings.Split(string(stderr), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	if len(lines) == 0 {
		return "stderr empty"
	}
	tail := []rune(strings.Join(lines[max(0, len(lines)-3):], " | "))
	if len(tail) > 300 {
		tail = append([]rune("…"), tail[len(tail)-300:]...)
	}
	return "stderr: " + installer.EscapeControl(string(tail))
}

// pluginDoctorTimer is the test seam of the clock a plugin doctor's
// pluginDoctorTimeout runs on; nil is the real clock.
var pluginDoctorTimer clock.Clock

// pluginDoctorContext is parent ended at pluginDoctorTimeout on
// pluginDoctorTimer, else on the real clock (as openProjectContext).
func pluginDoctorContext(parent context.Context) (context.Context, context.CancelFunc) {
	if pluginDoctorTimer != nil {
		return clock.WithTimeout(parent, pluginDoctorTimer, pluginDoctorTimeout)
	}
	return context.WithTimeout(parent, clock.Bound(pluginDoctorTimeout))
}
