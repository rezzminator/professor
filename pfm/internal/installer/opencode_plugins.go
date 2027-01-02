package installer

import (
	"bytes"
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
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// openCodePlugin is a plugin file OpenCode loads from its config dir's plugins/
// (it scans {plugin,plugins}/*.{ts,js} there), so every OpenCode chat on the
// host runs it, launched by pfm or not. Its staged copy carries one absolute
// path; a host where that is "" gets no copy.
type openCodePlugin struct {
	file, name, event string
	carried           func(home string, claudeDirs []string) (string, error)
	body              func(carried string) (string, error)
	stage             func(path, carried string) error
}

const pluginLogDirPluginName = "plugin-log-dir"

var openCodePlugins = []openCodePlugin{
	{
		"pfm-herdr.js", "herdr-state", "event", openCodePluginBinary,
		workbench.OpenCodeHerdrPluginBody, workbench.StageOpenCodeHerdrPlugin,
	},
	{
		"pfm-plugin-log-dir.js", pluginLogDirPluginName, "load", openCodePluginLogDir,
		workbench.OpenCodePluginLogDirPluginBody, workbench.StageOpenCodePluginLogDirPlugin,
	},
	{
		"crosschat.js", chatEnginePlugin, "load", openCodeInstalledPlugins,
		workbench.OpenCodeCrosschatPluginBody, workbench.StageOpenCodeCrosschatPlugin,
	},
}

// openCodePluginBinary is the pfm binary a plugin runs.
func openCodePluginBinary(home string, _ []string) (string, error) {
	return filepath.Join(home, ".local", "bin", "pfm"), nil
}

// openCodePluginLogDir is the PLUGIN_LOG_DIR the settings.json of claudeDirs
// set, "" when none does. This process's own value is one chat's, which a file
// every later chat loads never takes.
func openCodePluginLogDir(_ string, claudeDirs []string) (string, error) {
	env, err := claudelaunch.PluginLogEnv(nil, claudeDirs)
	if len(env) == 0 {
		return "", err
	}
	_, dir, _ := strings.Cut(env[0], "=")
	return dir, err
}

// openCodeInstalledPlugins is the first Claude account's record of installed
// plugins, where the crosschat every account gets by default is found; "" with
// no account.
func openCodeInstalledPlugins(_ string, claudeDirs []string) (string, error) {
	if len(claudeDirs) == 0 {
		return "", nil
	}
	return claudeplugin.InstallsPath(claudeDirs[0]), nil
}

// staging is where the plugin is staged for the OpenCode config path config: the
// plugins/ of the config's directory as written, the one OpenCode scans, never
// the directory a symlinked config file resolves into.
func (plugin openCodePlugin) staging(config string) string {
	return filepath.Join(filepath.Dir(config), "plugins", plugin.file)
}

// probeOpenCodePlugins is doctor's rows for the plugins install stages beside
// home's OpenCode config: MISSING when absent, STALE when a body is not the one
// install writes or install would remove it, UNREADABLE when it, or what it
// carries, cannot be read or rendered; none when current. A chat without one
// runs unreported in Herdr or logging to each plugin's fallback,
// so its absence is a failure, never silence.
func probeOpenCodePlugins(home string, claudeDirs []string) []HookProbeResult {
	var rows []HookProbeResult
	for _, plugin := range openCodePlugins {
		path := plugin.staging(OpenCodeConfigPath(home))
		row := HookProbeResult{
			Hook: ExpectedHook{Target: hookTargetOpenCode, File: path, Event: plugin.event, Name: plugin.name},
		}
		carried, err := plugin.carried(home, claudeDirs)
		var raw []byte
		var absent bool
		if err == nil {
			raw, absent, err = readHookFile(path)
		}
		if err == nil && carried == "" && (absent || !plugin.owns(raw)) {
			continue
		}
		if err == nil && !absent && carried != "" {
			var want string
			if want, err = plugin.body(carried); err == nil && string(raw) == want {
				continue
			}
		}
		switch {
		case err != nil:
			row.State, row.Error = stateUnreadable, err.Error()
		case absent:
			row.State = stateMissing
		default:
			row.State = stateStale
		}
		rows = append(rows, row)
	}
	return rows
}

// formerOpenCodePlugins are plugin files pfm once staged and no longer ships:
// crosschat's plugin under the name OpenCode listed the server by, and the
// retired engine guard. Every run removes them.
var formerOpenCodePlugins = []string{"pfm-crosschat.js", "pfm-engine-guard.js"}

func (installer *engine) removeFormerOpenCodePlugins(config string) error {
	var failed error
	for _, file := range formerOpenCodePlugins {
		path := openCodePlugin{file: file}.staging(config)
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			failed = errors.Join(failed, fmt.Errorf("look at the former OpenCode plugin %s: %w", path, err))
			continue
		}
		failed = errors.Join(failed, installer.change("remove "+path, func() error { return os.Remove(path) }))
	}
	return failed
}

// owns reports whether raw, found at the plugin's file, is pfm's to replace or
// remove. A `pfm-` name is pfm's own; crosschat.js is not, so only a copy
// exporting what pfm's exports is.
func (plugin openCodePlugin) owns(raw []byte) bool {
	return strings.HasPrefix(plugin.file, "pfm-") || bytes.Contains(raw, []byte("export const PfmCrosschat"))
}

// wireOpenCodePlugins stages the plugins beside the OpenCode config, or removes
// them on uninstall. It runs after ensureClaudeEnv, whose PLUGIN_LOG_DIR one of
// them carries: read back from the accounts' settings, or on a dry run, which
// wrote none, taken from what ensureClaudeEnv planned.
func (installer *engine) wireOpenCodePlugins() error {
	config := strings.TrimSpace(installer.options.OpenCodeConfigPath)
	if config == "" {
		installer.skip("no OpenCode config path configured — the OpenCode plugins have no home")
		return nil
	}
	failed := installer.removeFormerOpenCodePlugins(config)
	for _, plugin := range openCodePlugins {
		failed = errors.Join(failed, installer.wireOpenCodePlugin(plugin, config))
	}
	return failed
}

func (installer *engine) wireOpenCodePlugin(plugin openCodePlugin, config string) error {
	path := plugin.staging(config)
	current, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read OpenCode %s plugin %s: %w", plugin.name, path, err)
	}
	exists := err == nil
	if exists && !plugin.owns(current) {
		installer.warn(fmt.Sprintf("keep %s as it is: pfm did not write it", path), nil)
		return nil
	}
	var carried string
	if installer.options.Mode != ModeUninstall {
		// RosterConfigDirs: a --config-dir install leaves ClaudeAccounts nil, and
		// the roster's folder is still the one doctor judges this file against.
		roster := pfmconfig.Config{Accounts: installer.options.ClaudeAccounts}.ClaudeConfigDirs()
		dirs := append(slices.Clone(installer.options.RosterConfigDirs), roster...)
		if carried, err = plugin.carried(installer.options.Home, dirs); err != nil {
			installer.warn(fmt.Sprintf("keep %s as it is: %v", path, err), err)
			return nil
		}
		if plugin.name == pluginLogDirPluginName && !installer.apply && installer.plannedPluginLogDir != "" {
			carried = installer.plannedPluginLogDir
		}
	}
	if carried == "" {
		if !exists {
			return nil
		}
		return installer.change("remove "+path, func() error { return os.Remove(path) })
	}
	want, err := plugin.body(carried)
	if err != nil {
		return err
	}
	if exists && string(current) == want {
		installer.ok(path)
		return nil
	}
	return installer.change(changeDescription(path, exists), func() error {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fmt.Errorf("create OpenCode plugin dir %s: %w", filepath.Dir(path), err)
		}
		return plugin.stage(path, carried)
	})
}
