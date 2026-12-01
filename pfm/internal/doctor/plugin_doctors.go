package doctor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/installer"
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

// pluginDoctorWindow is how far back a plugin doctor looks for logged faults
// when its plugin was installed or updated earlier.
const pluginDoctorWindow = 24 * time.Hour

// pluginDoctorLine is the contract's grammar of every stdout line of a plugin doctor.
var pluginDoctorLine = regexp.MustCompile(`^(ok|WARN|FAIL) [a-z0-9][a-z0-9.-]*: .+$`)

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
	"XDG_CACHE_HOME", "LANG", "LC_ALL", "USER", "LOGNAME",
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
// (runPluginDoctor). A WARN line counts one warning and a FAIL line one failure
// in tally, so doctor is clean only when every plugin is.
func printPluginDoctors(
	ctx context.Context,
	stdout io.Writer,
	dirs []string,
	host pluginDoctorHost,
	tally *doctorTally,
) {
	doctors, err := listPluginDoctors(dirs, host.clock.Now())
	if err != nil {
		tally.fail()
		fmt.Fprintf(stdout, "doctor: plugin_doctors could not list the plugins to check: %s — repair the file named, "+
			"then rerun pfm doctor\n", installer.EscapeControl(err.Error()))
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
			switch {
			case strings.HasPrefix(line, "WARN "):
				tally.warn()
			case strings.HasPrefix(line, "FAIL "):
				tally.fail()
			}
			fmt.Fprintf(stdout, "doctor: plugin %s: %s\n", doctor.name, line)
		}
	}
}

// listPluginDoctors is the doctor of every {name}@professor key set true in
// the enabledPlugins of a dir's settings.json with an entry in its
// plugins/installed_plugins.json, one per root by physical path (dirs sharing
// one plugins dir run each root once, with the first dir's settings), sorted
// by name then root. The root is the folder Claude Code loads the plugin from:
// a directory marketplace's folder for it (a checkout host's copy), else the
// entry's installPath, whose cache dir a same-version update never refreshes. A record that cannot be read is an error beside
// the doctors of every dir that could.
func listPluginDoctors(dirs []string, now time.Time) ([]pluginDoctor, error) {
	var doctors []pluginDoctor
	var failed error
	seen := map[string]bool{}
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
			if marketplace != pfmconfig.ProfessorMarketplace {
				continue
			}
			folder, err := claudeplugin.DirectoryRoot(known[marketplace], name)
			if err != nil {
				failed = errors.Join(failed, err)
				continue
			}
			for _, install := range installs[id] {
				root := install.InstallPath
				if folder != "" {
					root = folder
				}
				if root == "" || !firstVisit(seen, root) {
					continue
				}
				doctors = append(doctors, pluginDoctor{
					name: name, root: root, configDir: dir, settingsEnv: settingsEnv,
					since: pluginDoctorSince(now, install),
				})
			}
		}
	}
	slices.SortFunc(doctors, func(a, b pluginDoctor) int {
		return strings.Compare(a.name+"\x00"+a.root, b.name+"\x00"+b.root)
	})
	return doctors, failed
}

// pluginDoctorSettingsEnv is every string member of the env block of dir's
// settings.json as NAME=value, sorted, except the variables the contract sets
// itself (HOME, CLAUDE_PLUGIN_ROOT, CLAUDE_CONFIG_DIR); a member of another
// JSON type is left out, as Claude Code sets no variable from it. A file that
// cannot be read or parsed returns its error.
func pluginDoctorSettingsEnv(dir string) ([]string, error) {
	settings, err := claudeplugin.ReadSettings(filepath.Join(dir, "settings.json"))
	if err != nil {
		return nil, err
	}
	block, _ := settings["env"].(map[string]any)
	var env []string
	for name, raw := range block {
		value, isString := raw.(string)
		if !isString || slices.Contains(pluginDoctorContractEnv, name) {
			continue
		}
		env = append(env, name+"="+value)
	}
	slices.Sort(env)
	return env, nil
}

// pluginDoctorSince is the later of now − pluginDoctorWindow and the install's
// lastUpdated (else, absent or unreadable, installedAt), rounded up to the whole second, RFC 3339 in
// UTC: a fault an older version of the plugin logged never reddens its doctor.
func pluginDoctorSince(now time.Time, install claudeplugin.Install) string {
	since := now.Add(-pluginDoctorWindow)
	for _, stamp := range []string{install.LastUpdated, install.InstalledAt} {
		if updated, err := time.Parse(time.RFC3339, stamp); err == nil {
			if updated.After(since) {
				since = updated
			}
			break
		}
	}
	if whole := since.Truncate(time.Second); !whole.Equal(since) {
		since = whole.Add(time.Second)
	}
	return since.UTC().Format(time.RFC3339)
}
