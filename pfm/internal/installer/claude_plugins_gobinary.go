package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// goPluginBuildTimeout bounds one plugin build: a cold module cache
// downloads its dependencies first.
const goPluginBuildTimeout = 10 * time.Minute

// goPluginVersionPattern is a version the wrapper accepts as a path element.
var goPluginVersionPattern = lazyregexp.MustCompile(`^[0-9A-Za-z._+-]+$`)

// goPluginEnvDropped are the variables a plugin build does not inherit:
// each would build another binary than the wrapper runs on this host.
var goPluginEnvDropped = []string{"GOFLAGS", "GOEXPERIMENT", "GOOS", "GOARCH", "CGO_ENABLED", "GOWORK"}

// goPluginEnvPinned replaces them: a GOFLAGS set in the environment also
// outranks one `go env -w` wrote, and GOWORK=off ignores any go.work above the
// checkout.
var goPluginEnvPinned = []string{"CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=-mod=readonly"}

// goBinaryPlugin is how one plugin's wrapper finds the binary of its version.
type goBinaryPlugin struct {
	binaryPath      func(paths.Env, string, string) (string, error)
	hookEnvironment bool
	// mode is the version directory's and the binary's.
	mode os.FileMode
	// lock is the directory the wrapper holds while it downloads; with lockPID
	// its file pid names the holder.
	lock    func(binary string) string
	lockPID bool
	// stableLink: bin/{plugin} beside the version directories links the one in use.
	stableLink bool
}

// goBinaryPlugins are plugins whose local copies need a matching Go binary.
var goBinaryPlugins = map[string]goBinaryPlugin{
	callmeterPlugin: {
		binaryPath:      callmeterBinaryPath,
		hookEnvironment: true,
		mode:            0o755,
		lock:            callmeterLock,
	},
	harvesterPlugin: {
		binaryPath:      harvesterBinaryPath,
		hookEnvironment: true,
		mode:            0o700,
		lock:            harvesterLock,
		lockPID:         true,
		stableLink:      true,
	},
}

// goPluginEnvironment is the environment name's wrapper resolves its home in.
func (installer *engine) goPluginEnvironment(name string) paths.Env {
	if goBinaryPlugins[name].hookEnvironment {
		return ClaudePluginEnvironment(installer.env(), installer.options.ClaudeEnv)
	}
	return installer.env()
}

// ensureGoPluginBinary builds target's binary from its checkout and puts it
// where the copy's wrapper runs it, when the bytes there differ.
func (installer *engine) ensureGoPluginBinary(ctx context.Context, target *ClaudePluginTarget) error {
	plugin := goBinaryPlugins[target.Name]
	version, err := goPluginCheckoutVersion(target.Checkout)
	if err != nil {
		return err
	}
	binary, err := plugin.binaryPath(installer.goPluginEnvironment(target.Name), installer.options.Home, version)
	if err != nil {
		return err
	}
	module := filepath.Dir(filepath.Dir(target.Checkout))
	if !installer.apply {
		return installer.change(
			"build "+target.Name+" "+version+" from "+module+" and place it at "+binary+" when it differs", nil,
		)
	}
	goBinary, err := installer.processRunner().LookPath("go")
	if err != nil {
		return fmt.Errorf("build "+target.Name+" %s from %s: go not found: %w", version, module, err)
	}
	if err := os.MkdirAll(filepath.Dir(binary), plugin.mode); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(binary), err)
	}
	// The build lands in a scratch dir beside the binary, so placing it is a rename.
	staging, err := os.MkdirTemp(filepath.Dir(binary), "."+target.Name+".build-")
	if err != nil {
		return fmt.Errorf("stage the "+target.Name+" build: %w", err)
	}
	defer func() { _ = os.RemoveAll(staging) }()
	built := filepath.Join(staging, target.Name)
	argv := []string{
		goBinary, "build", "-trimpath", "-buildvcs=false",
		"-ldflags", "-s -w -buildid= -X main.version=" + version,
		"-o", built, "./cmd/" + target.Name,
	}
	options := deps.RunOptions{Dir: module, Env: goPluginBuildEnvironment()}
	if err := runPluginCommandWithin(
		ctx, installer.claudePluginTimer, installer.processRunner(), argv, options, goPluginBuildTimeout,
	); err != nil {
		return fmt.Errorf("build "+target.Name+" %s in %s: %w", version, module, err)
	}
	fresh, err := os.ReadFile(built)
	if err != nil {
		return fmt.Errorf("read the "+target.Name+" build %s: %w", built, err)
	}
	if len(fresh) == 0 {
		return fmt.Errorf("build "+target.Name+" %s in %s: the build wrote no binary at %s", version, module, built)
	}
	current, err := os.ReadFile(binary)
	switch {
	case err == nil && bytes.Equal(current, fresh) && goPluginExecutable(binary):
		installer.ok(target.Name + " binary " + binary + " matches the build of " + module)
		return installer.linkGoPluginBinary(plugin, binary)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("read %s: %w", binary, err)
	}
	existed := err == nil
	message := "place " + target.Name + " " + version + " built from " + module + " at " + binary
	if existed {
		message += ", the binary there kept as " + binary + ".prev"
	}
	if err := installer.change(message, func() error {
		return placeGoPluginBinary(plugin, built, binary, existed)
	}); err != nil {
		return err
	}
	return installer.linkGoPluginBinary(plugin, binary)
}

// goPluginCheckoutVersion is the version in the checkout's
// .claude-plugin/plugin.json, which the copy's wrapper reads too.
func goPluginCheckoutVersion(checkout string) (string, error) {
	version, err := ClaudePluginCheckoutVersion(checkout)
	if err != nil {
		return "", err
	}
	// "." and ".." pass the wrapper's character set but leave bin/{version}/.
	if !goPluginVersionPattern.MatchString(version) || version == "." || version == ".." {
		return "", fmt.Errorf(
			"%s: version %q is not one its wrapper runs",
			filepath.Join(checkout, ".claude-plugin", "plugin.json"),
			EscapeControl(version),
		)
	}
	return version, nil
}

// ClaudePluginCheckoutVersion is the version in a plugin checkout's
// .claude-plugin/plugin.json, the one its checkout copy is installed at; empty when
// the file names none. A file that cannot be read or parsed returns its error.
func ClaudePluginCheckoutVersion(checkout string) (string, error) {
	path := filepath.Join(checkout, ".claude-plugin", "plugin.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	var manifest struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return "", fmt.Errorf("parse %s: %w", path, err)
	}
	return manifest.Version, nil
}

// GoPluginBinaryGap reports an enabled local Go plugin whose matching binary cannot run.
func GoPluginBinaryGap(env paths.Env, home string, target ClaudePluginTarget) (gap ClaudePluginGap, ok bool) {
	plugin, supported := goBinaryPlugins[target.Name]
	if !supported || !target.Local || target.InstallOnly {
		return ClaudePluginGap{}, false
	}
	problem := "plugin " + target.ID + " binary "
	version, err := goPluginCheckoutVersion(target.Checkout)
	if err != nil {
		return ClaudePluginGap{Problem: problem + "cannot be checked: " + err.Error(), Fix: ClaudePluginRepair}, true
	}
	binary, err := plugin.binaryPath(env, home, version)
	if err != nil {
		return ClaudePluginGap{Problem: problem + "cannot be checked: " + err.Error(), Fix: ClaudePluginRepair}, true
	}
	_, err = os.Stat(binary)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		problem += binary + " missing: its wrapper would download a release binary, which an unreleased version fails"
	case err != nil:
		problem += binary + " cannot be read: " + err.Error()
	case !goPluginExecutable(binary):
		problem += binary + " is not an executable file"
	default:
		return ClaudePluginGap{}, false
	}
	return ClaudePluginGap{Problem: problem, Fix: ClaudePluginRepair}, true
}
