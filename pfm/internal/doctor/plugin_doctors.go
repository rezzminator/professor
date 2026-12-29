package doctor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// pluginDoctorTimeout is how long one plugin doctor may run: the plugin doctor
// contract has it finish within 20 s on a loaded host and pfm kill it at 30 s.
const pluginDoctorTimeout = 30 * time.Second

// pluginDoctorWaitDelay bounds the wait for a killed doctor's output pipes,
// held open by a descendant that left its process group.
const pluginDoctorWaitDelay = 5 * time.Second

// pluginDoctorOutputLimit is how much of a doctor's stdout and of its stderr
// pfm keeps: far past any honest report, so a flood cannot grow pfm's memory.
const pluginDoctorOutputLimit = 1 << 20

// pluginDoctorLine is the contract's grammar of every stdout line of a plugin doctor.
var pluginDoctorLine = lazyregexp.MustCompile(`^(ok|WARN|FAIL) [a-z0-9][a-z0-9.-]*: .+$`)

// pluginDoctorPassEnv are the variables of pfm's own environment a plugin
// doctor inherits beside the contract's and its config dir's settings env, one
// the settings env sets winning, as Claude Code's own does for hooks: what a plugin's runtime
// fallbacks (log folder, socket, temp dir) and its interpreter read.
// shortcut: a fixed allowlist, not the whole environment, so a PLUGIN_LOG_DIR
// or CLAUDE_* pfm inherited from a chat never leaks in; widen it when a
// plugin's runtime reads another variable.
// pluginDoctorContractEnv are the variables the contract sets for every plugin
// doctor, never taken from settings.json or pfm's environment.
var pluginDoctorContractEnv = []string{"HOME", "CLAUDE_PLUGIN_ROOT", "CLAUDE_CONFIG_DIR"}

var pluginDoctorPassEnv = []string{
	"PATH", "TMPDIR", "XDG_RUNTIME_DIR", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME",
	"XDG_CACHE_HOME", "LANG", "LC_ALL", "USER", "LOGNAME", paths.EnvCrosschatHome,
}

// pluginDoctor is one plugin doctor to run: the plugin's bare name, the root
// Claude Code loads it from, the config dir it was found in, the --since it is
// asked for and settingsEnv, the NAME=value pairs of that dir's settings.json
// env block, sorted: what Claude Code sets for the plugin's hooks, PLUGIN_LOG_DIR
// and a binary override such as ENGINE_SYNC_BIN among them.
type pluginDoctor struct {
	name, root, configDir, since string
	settingsEnv                  []string
}

// pluginDoctorHost is what printPluginDoctors runs on: pfm's environment and
// home, its exec seam and the clock its window is read from.
type pluginDoctorHost struct {
	home   string
	env    paths.Env
	runner deps.Runner
	clock  clock.Clock
}

// printPluginDoctors runs the doctor of every {name}@professor plugin enabled
// and installed in a Claude config dir of dirs (listPluginDoctors), all at
// once, each killed at pluginDoctorTimeout, and prints one section per plugin,
// sorted: a header line naming its root and window, then each line it printed
// (runPluginDoctor). A WARN or FAIL line counts one warning in tally, never a
// failure: failures make pfm update roll back, and a plugin's own health is
// nothing pfm can repair. Only a record pfm cannot read is a failure.
func printPluginDoctors(
	ctx context.Context,
	stdout io.Writer,
	dirs []string,
	host pluginDoctorHost,
	tally *doctorTally,
) {
	doctors, err := listPluginDoctors(dirs, tally.ignored, host.clock.Now())
	if err != nil {
		tally.failures += printRow(
			stdout,
			"doctor: plugin_doctors could not list the plugins to check: %s — repair the file named, "+
				"then rerun pfm doctor\n",
			installer.EscapeControl(err.Error()),
		)
	}
	results := make([][]string, len(doctors))
	var group sync.WaitGroup
	for index := range doctors {
		group.Go(func() { results[index] = runPluginDoctor(ctx, host, doctors[index]) })
	}
	group.Wait()
	for index, doctor := range doctors {
		fmt.Fprintf(stdout, "doctor: plugin %s — %s, faults since %s\n", doctor.name, doctor.root, doctor.since)
		for _, line := range results[index] {
			if strings.HasPrefix(line, "WARN ") || strings.HasPrefix(line, "FAIL ") {
				tally.warn()
			}
			fmt.Fprintf(stdout, "doctor: plugin %s: %s\n", doctor.name, line)
		}
	}
}

// listPluginDoctors is the doctor of every {name}@professor key set true in
// the enabledPlugins of a dir's settings.json with an entry in its
// plugins/installed_plugins.json, one per root by physical path (dirs sharing
// one plugins dir run each root once, with the first dir's settings), sorted
// by name then root; an ignored plugin is not looked up. The root is the folder Claude Code loads the plugin from:
// a directory marketplace's folder for it (a checkout host's copy), else the
// user-scope entry's installPath, whose cache dir a same-version update never
// refreshes; a project or local entry's copy is another project's, which this
// dir never loads. A root several entries share takes the latest window of
// them all. A record that cannot be read is an error beside the doctors of
// every dir that could.
func listPluginDoctors(dirs []string, ignored ignoredPlugins, now time.Time) ([]pluginDoctor, error) {
	var doctors []pluginDoctor
	var failed error
	rootIndex := map[string]int{}
	for _, dir := range dirs {
		enabled, err := claudeplugin.EnabledPlugins(dir)
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		installs, err := claudeplugin.ReadInstalls(dir)
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		_, known, err := claudeplugin.ReadKnownMarketplaces(dir)
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		settingsEnv, err := pluginDoctorSettingsEnv(dir)
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		for _, id := range enabled {
			name, marketplace, _ := strings.Cut(id, "@")
			if marketplace != pfmconfig.ProfessorMarketplace || ignored.has(name) {
				continue
			}
			folder, err := claudeplugin.DirectoryRoot(known[marketplace], name)
			if err != nil {
				failed = errors.Join(failed, err)
				continue
			}
			copiedAt := pluginCopiedAt(folder)
			for _, install := range installs[id] {
				root := install.InstallPath
				if folder != "" {
					root = folder
				} else if install.Scope != "" && install.Scope != "user" {
					continue
				}
				if root == "" {
					continue
				}
				// Every since is RFC 3339 UTC in whole seconds, so the later one sorts last.
				since := pluginDoctorSince(now, install, copiedAt)
				physical := paths.PhysicalPath(root)
				if index, seen := rootIndex[physical]; seen {
					doctors[index].since = max(doctors[index].since, since)
					continue
				}
				rootIndex[physical] = len(doctors)
				doctors = append(doctors, pluginDoctor{
					name: name, root: root, configDir: dir, settingsEnv: settingsEnv, since: since,
				})
			}
		}
	}
	slices.SortFunc(doctors, func(a, b pluginDoctor) int {
		return strings.Compare(a.name+"\x00"+a.root, b.name+"\x00"+b.root)
	})
	return doctors, failed
}

// pluginDoctorSettingsEnv is every string, number and boolean member of the env
// block of dir's settings.json as NAME=value (claudelaunch.ScalarEnvText), sorted,
// except the variables the contract sets itself (HOME, CLAUDE_PLUGIN_ROOT,
// CLAUDE_CONFIG_DIR); a null, object or list member is left out. A file that
// cannot be read or parsed returns its error.
func pluginDoctorSettingsEnv(dir string) ([]string, error) {
	settings, err := claudeplugin.ReadSettings(filepath.Join(dir, "settings.json"))
	if err != nil {
		return nil, err
	}
	block, _ := settings["env"].(map[string]any)
	var env []string
	for name, raw := range block {
		value, set, err := claudelaunch.ScalarEnvText(raw)
		if err != nil || !set || slices.Contains(pluginDoctorContractEnv, name) { // an object or list sets no variable
			continue
		}
		env = append(env, name+"="+value)
	}
	slices.Sort(env)
	return env, nil
}
