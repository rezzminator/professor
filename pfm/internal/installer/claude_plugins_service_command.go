package installer

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// pluginServiceLaunchTimeout bounds a launcher: a minute for its lock, two for its download.
const pluginServiceLaunchTimeout = 5 * time.Minute

// pluginLauncherArg is what a launcher is run with to put its binary in place and do nothing else.
const pluginLauncherArg = "version"

// serviceAbsent is the state a service answers replace with when none runs.
const serviceAbsent = "absent"

type pluginServiceReplacement struct {
	State           string `json:"state"` // absent, started, current or replaced
	PreviousVersion string `json:"previous_version"`
	Error           string `json:"error"`
}

type pluginServiceStatus struct {
	Running *bool  `json:"running"` // only ever false, beside error
	Error   string `json:"error"`
	Version string `json:"version"`
	PID     int    `json:"pid"`
	SHA256  string `json:"executable_sha256"` // empty from a release older than the field
	// Started is when the service came up.
	Started time.Time `json:"started"`
}

// pluginServiceCommand runs the binary this pass installed.
type pluginServiceCommand struct {
	installer             *engine
	ctx                   context.Context
	name, binary, version string
}

func (command pluginServiceCommand) run(argv []string, extra string, timeout time.Duration) (deps.RunResult, error) {
	// The environment Claude gives the plugin: the service resolves its state and log from it.
	overrides := command.installer.options.ClaudeEnv
	var environment []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if _, replaced := overrides[name]; !replaced {
			environment = append(environment, entry)
		}
	}
	for name, value := range overrides {
		environment = append(environment, name+"="+value)
	}
	if extra != "" {
		environment = append(environment, extra)
	}
	return runPluginCommandOutput(command.ctx, command.installer.claudePluginTimer, command.installer.processRunner(),
		argv, deps.RunOptions{Env: environment}, timeout)
}

// launch has the launcher of the plugin installed at source put its released
// binary in place behind the stable link, then checks the bytes there against the
// plugin's checksums: an older launcher runs any binary it finds.
func (command pluginServiceCommand) launch(source string, service pluginService) error {
	launcher := filepath.Join(source, service.launcher)
	// A missing binary reads as no digest: the launcher downloads it.
	before, _ := fileSHA256(command.binary)
	if _, err := command.run(
		[]string{launcher, pluginLauncherArg},
		service.verify,
		pluginServiceLaunchTimeout,
	); err != nil {
		return fmt.Errorf("install the released %s %s through %s: %w", command.name, command.version, launcher, err)
	}
	after, err := fileSHA256(command.binary)
	if err != nil {
		return fmt.Errorf("%s left no binary: %w", launcher, err)
	}
	goos, goarch := paths.Platform()
	released, err := releasedSHA256(filepath.Join(source, service.sums),
		fmt.Sprintf("%s_%s_%s_%s", command.name, command.version, goos, goarch))
	if err != nil {
		return err
	}
	if after != released {
		return fmt.Errorf("%s is not the released %s %s, and that release's launcher keeps a binary already in place"+
			" — run rm %s && pfm install --yes", command.binary, command.name, command.version,
			shellCommandLine(command.binary))
	}
	if after == before {
		command.installer.ok(command.name + " binary " + command.binary + " is the released " + command.version)
		return nil
	}
	return command.installer.change("released "+command.name+" "+command.version+" installed at "+command.binary, nil)
}

// swap replaces the running service and reads it back.
func (command pluginServiceCommand) swap(service pluginService) error {
	replaced, err := command.replace(service)
	if err != nil {
		return err
	}
	status, err := command.status(service)
	if err != nil {
		return err
	}
	daemon := command.name + " daemon"
	if status.Running != nil {
		if replaced.State == serviceAbsent {
			command.installer.ok(daemon + " not running: nothing to replace, its next start runs " + command.version)
			return nil
		}
		return fmt.Errorf("%s does not run after its replacement by %s: %s — run %s",
			daemon, command.version, status.Error, command.fix(service, replaced))
	}
	expected, err := fileSHA256(command.binary)
	if err != nil {
		return err
	}
	placed, err := os.Stat(command.binary)
	if err != nil {
		return err
	}
	build, answer := "", "the build installed"
	switch {
	case status.Version == command.version && status.SHA256 == expected:
	case status.Version == command.version && replaced.State == "" && status.SHA256 == "" &&
		!status.Started.Before(placed.ModTime()):
		// A release without replace neither names nor swaps another build of one
		// version: one is known by having started before the binary was put in place.
		answer = "the version installed; this release names no build to compare"
	case status.Version == command.version:
		build = " of another build"
		fallthrough
	default:
		return fmt.Errorf("%s runs %s%s (pid %d), expected %s from %s — run %s", daemon, status.Version, build,
			status.PID, command.version, command.binary, command.fix(service, replaced))
	}
	running := fmt.Sprintf("%s runs %s (pid %d)", daemon, status.Version, status.PID)
	switch {
	case replaced.PreviousVersion != "":
		return command.installer.change(running+", swapped in for "+replaced.PreviousVersion+
			": calls in flight finish on the old daemon", nil)
	case replaced.State == "started":
		return command.installer.change(running+", started: its external gateway wants it", nil)
	}
	command.installer.ok(running + ", " + answer)
	return nil
}

// fix is the command that repairs a service left on another build.
func (command pluginServiceCommand) fix(service pluginService, replaced pluginServiceReplacement) string {
	argv := service.replace
	if replaced.State == "" {
		argv = service.stop
	}
	return shellCommandLine(append([]string{command.binary}, argv...)...)
}

// replace hands the running service over. The answer of a release without the
// replace command, which takes its name for a document to read, has no state:
// its proxy then replaces an older daemon.
func (command pluginServiceCommand) replace(service pluginService) (pluginServiceReplacement, error) {
	argv := append([]string{command.binary}, service.replace...)
	result, runErr := command.run(argv, "", claudePluginCommandTimeout)
	var replaced pluginServiceReplacement
	parseErr := json.Unmarshal(result.Stdout, &replaced)
	switch {
	case parseErr == nil && runErr == nil && replaced.State != "":
		return replaced, nil
	case parseErr == nil && replaced.Error != "", command.ctx.Err() != nil, errors.Is(runErr, context.DeadlineExceeded):
		return replaced, fmt.Errorf(
			"replace the running %s daemon: %w — run %s",
			command.name,
			runErr,
			shellCommandLine(argv...),
		)
	}
	replaced = pluginServiceReplacement{}
	status, err := command.status(service)
	if err != nil {
		return replaced, err
	}
	if status.Running != nil {
		replaced.State = serviceAbsent
		return replaced, nil
	}
	if status.Version != command.version {
		if _, err := command.run(
			append([]string{command.binary}, service.proxy...),
			"",
			claudePluginCommandTimeout,
		); err != nil {
			return replaced, fmt.Errorf("replace the running %s daemon %s: %w", command.name, status.Version, err)
		}
		replaced.PreviousVersion = status.Version
	}
	return replaced, nil
}

// status reads the running service; one that does not run is an answer, one
// that cannot be read an error.
func (command pluginServiceCommand) status(service pluginService) (pluginServiceStatus, error) {
	result, runErr := command.run(append([]string{command.binary}, service.status...), "", claudePluginCommandTimeout)
	var status pluginServiceStatus
	if err := json.Unmarshal(result.Stdout, &status); err != nil {
		return status, fmt.Errorf("read the running %s daemon's version: %w", command.name, errors.Join(runErr, err))
	}
	if status.Running != nil && !strings.Contains(status.Error, "daemon is absent") {
		return status, fmt.Errorf("read the running %s daemon's version: %s", command.name, status.Error)
	}
	if status.Running == nil && status.Version == "" {
		return status, fmt.Errorf("read the running %s daemon's version: %w", command.name,
			errors.Join(runErr, errors.New("its status names none")))
	}
	return status, nil
}

func fileSHA256(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}
