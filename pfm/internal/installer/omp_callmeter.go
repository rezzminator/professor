package installer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// callmeterOMPRow opens every line of the step.
const callmeterOMPRow = "callmeter in omp: "

// callmeter's verbs under its `omp` subcommand.
const (
	callmeterInstall   = "install"
	callmeterUninstall = "uninstall"
)

// callmeterOMPListed is the `omp` subcommand in callmeter's help: in the list
// of its first line or as a line of its own.
var callmeterOMPListed = lazyregexp.MustCompile(`(?m)[{|]omp[|}]|^\s+omp\s`)

// Callmeter is the callmeter plugin Claude Code runs: its folder, empty when
// none is enabled and installed, its version and that version's binary, which
// the plugin's launcher may still have to download.
type Callmeter struct{ Root, Version, Binary string }

// FindCallmeter is the callmeter of the first of dirs, Claude config dirs, that
// has one. A record that could not be read is an error only when no dir has one.
func FindCallmeter(env paths.Env, home string, dirs []string) (Callmeter, error) {
	var failed error
	for _, dir := range dirs {
		roots, err := claudeplugin.Roots(dir, callmeterPlugin)
		failed = errors.Join(failed, err)
		for _, root := range roots {
			if root.Dir == "" {
				continue
			}
			version, err := goPluginCheckoutVersion(root.Dir)
			if err != nil {
				failed = errors.Join(failed, err)
				continue
			}
			binary, err := callmeterBinaryPath(env, home, version)
			return Callmeter{Root: root.Dir, Version: version, Binary: binary}, err
		}
	}
	return Callmeter{}, failed
}

// CallmeterKnowsOMP reports whether binary, a callmeter in place, has the `omp`
// subcommand.
func CallmeterKnowsOMP(ctx context.Context, runner deps.Runner, binary string) (bool, error) {
	help, err := runPluginCommandOutput(
		ctx, nil, runner, []string{binary, "help"}, deps.RunOptions{}, claudePluginCommandTimeout,
	)
	return callmeterOMPListed.Match(help.Stdout), err
}

// CallmeterOMPExtension is the extension callmeter keeps in an omp home.
func CallmeterOMPExtension(home string) string {
	return filepath.Join(home, "extensions", "callmeter.ts")
}

// OMPExtensionHomes is homes less each whose extensions folder is an earlier one's.
func OMPExtensionHomes(homes []string) []string {
	var seen, distinct []string
	for _, home := range homes {
		folder := paths.PhysicalPath(filepath.Join(home, "extensions"))
		if !slices.Contains(seen, folder) {
			seen, distinct = append(seen, folder), append(distinct, home)
		}
	}
	return distinct
}

// wireOMPCallmeter has callmeter put its extension into every omp home, or take
// it back on uninstall. The file is callmeter's: pfm only runs `callmeter omp
// install|uninstall` through the plugin's launcher and tells what it changed. No
// callmeter, or one without that subcommand, skips the step.
func (installer *engine) wireOMPCallmeter(ctx context.Context) error {
	uninstall := installer.options.Mode == ModeUninstall
	var homes []string
	for _, home := range OMPExtensionHomes(installer.ompHomesPresent()) {
		if _, err := os.Lstat(CallmeterOMPExtension(home)); uninstall && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		homes = append(homes, home)
	}
	if len(homes) == 0 {
		return nil
	}
	skip := func(reason string) {
		if uninstall {
			reason += "; left in place: " + CallmeterOMPExtension(homes[0])
		}
		installer.skip(callmeterOMPRow + reason)
	}
	callmeter, err := FindCallmeter(
		installer.goPluginEnvironment(callmeterPlugin), installer.options.Home, installer.claudePluginDirs(),
	)
	if err != nil {
		return installer.fail(fmt.Errorf("%scannot tell which callmeter Claude Code runs: %w", callmeterOMPRow, err))
	}
	if callmeter.Root == "" {
		planned := slices.ContainsFunc(installer.options.ClaudePlugins, func(plugin pfmconfig.ClaudePlugin) bool {
			return plugin.Name() == callmeterPlugin
		})
		if installer.apply || uninstall || !planned {
			skip("no callmeter plugin enabled and installed in Claude Code")
			return nil
		}
	}
	// A preview runs no launcher that would download a binary.
	if !installer.apply && (callmeter.Root == "" || paths.ExecutableFile(callmeter.Binary) != nil) {
		return installer.change(
			callmeterOMPRow+"run callmeter omp "+installer.callmeterOMPVerb()+" once its binary is in place, if it has omp",
			nil,
		)
	}
	launcher := filepath.Join(callmeter.Root, "libexec", callmeterPlugin)
	command := pluginServiceCommand{installer: installer, ctx: ctx, name: callmeterPlugin}
	help, err := command.run([]string{launcher, "help"}, "", pluginServiceLaunchTimeout)
	if err != nil {
		skip("callmeter " + callmeter.Version + " does not run: " + EscapeControl(err.Error()))
		return nil
	}
	if !callmeterOMPListed.Match(help.Stdout) {
		skip("callmeter " + callmeter.Version + " has no omp subcommand; a later version records omp chats")
		return nil
	}
	// callmeter writes the variables it runs under into the extension, since omp reads no Claude settings.
	logs, err := claudelaunch.PluginLogEnv(nil, installer.claudePluginDirs())
	if err != nil {
		installer.warn(callmeterOMPRow+"its logs go to callmeter's own folder: "+err.Error(), err)
	}
	var failed error
	for _, home := range homes {
		if err := installer.runCallmeterOMP(command, launcher, home, strings.Join(logs, "")); err != nil {
			failed = errors.Join(failed, installer.fail(fmt.Errorf("%s%w", callmeterOMPRow, err)))
		}
	}
	return failed
}

func (installer *engine) callmeterOMPVerb() string {
	if installer.options.Mode == ModeUninstall {
		return callmeterUninstall
	}
	return callmeterInstall
}

// runCallmeterOMP runs callmeter's verb on one home and tells what became of
// the extension: only callmeter knows whether the one there is current.
func (installer *engine) runCallmeterOMP(command pluginServiceCommand, launcher, home, logs string) error {
	path, verb := CallmeterOMPExtension(home), installer.callmeterOMPVerb()
	line := "callmeter omp " + verb + " --home " + home
	before, existed, err := readOMPExtension(path)
	if err != nil {
		return err
	}
	if !installer.apply {
		message := "create " + path
		switch {
		case verb == callmeterUninstall:
			message = "remove " + path
		case existed:
			message = "rewrite " + path + " when it differs"
		}
		return installer.change(callmeterOMPRow+message+": "+line, nil)
	}
	argv := []string{launcher, pfmengine.MustLookup(pfmengine.OMP).LongName, verb, "--home", home}
	if _, err := command.run(argv, logs, claudePluginCommandTimeout); err != nil {
		return err
	}
	after, exists, err := readOMPExtension(path)
	switch {
	case err != nil:
		return err
	case verb == callmeterUninstall && exists:
		installer.skip(callmeterOMPRow + "callmeter kept " + path + ": not its own file")
	case verb == callmeterUninstall:
		return installer.change("remove "+path+": "+line, nil)
	case !exists:
		return fmt.Errorf("%s left no %s", line, path)
	case existed && bytes.Equal(before, after):
		installer.ok(path)
	case existed:
		return installer.change("rewrite "+path+": "+line, nil)
	default:
		return installer.change("create "+path+": "+line, nil)
	}
	return nil
}

func readOMPExtension(path string) (content []byte, exists bool, err error) {
	content, err = os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read omp extension %s: %w", path, err)
	}
	return content, true, nil
}
