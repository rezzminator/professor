package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// openCodePlugin is a plugin file OpenCode loads from its config dir's plugins/
// (it scans {plugin,plugins}/*.{ts,js} there), so every OpenCode chat on the
// host runs it, launched by pfm or not.
type openCodePlugin struct {
	file, name, event string
	body              func(pfmBinary string) (string, error)
	stage             func(path, pfmBinary string) error
}

var openCodePlugins = []openCodePlugin{
	{
		"pfm-engine-guard.js", "engine-guard", "tool.execute.before",
		workbench.OpenCodeEngineGuardPluginBody, workbench.StageOpenCodeEngineGuardPlugin,
	},
	{
		"pfm-herdr.js", "herdr-state", "event",
		workbench.OpenCodeHerdrPluginBody, workbench.StageOpenCodeHerdrPlugin,
	},
}

// staging is where the plugin is staged for the OpenCode config path config, and
// the pfm binary it runs: the plugins/ of the config's directory as written, the
// one OpenCode scans, never the directory a symlinked config file resolves into.
func (plugin openCodePlugin) staging(home, config string) (path, binary string) {
	return filepath.Join(filepath.Dir(config), "plugins", plugin.file),
		filepath.Join(home, ".local", "bin", "pfm")
}

// probeOpenCodePlugins is doctor's rows for the plugins install stages beside
// home's OpenCode config: MISSING when absent, STALE when a body is not the one
// install writes, UNREADABLE when it cannot be read or rendered; none when
// current. A chat without one runs on unguarded, or unreported in Herdr, so its
// absence is a failure, never silence.
func probeOpenCodePlugins(home string) []HookProbeResult {
	var rows []HookProbeResult
	for _, plugin := range openCodePlugins {
		path, binary := plugin.staging(home, OpenCodeConfigPath(home))
		row := HookProbeResult{
			Hook: ExpectedHook{Target: hookTargetOpenCode, File: path, Event: plugin.event, Name: plugin.name},
		}
		raw, absent, err := readHookFile(path)
		if err == nil && !absent {
			var want string
			if want, err = plugin.body(binary); err == nil && string(raw) == want {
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

// wireOpenCodePlugins stages the plugins beside the OpenCode config, or removes
// them on uninstall.
func (installer *engine) wireOpenCodePlugins() error {
	config := strings.TrimSpace(installer.options.OpenCodeConfigPath)
	if config == "" {
		installer.skip("no OpenCode config path configured — the OpenCode plugins have no home")
		return nil
	}
	var failed error
	for _, plugin := range openCodePlugins {
		failed = errors.Join(failed, installer.wireOpenCodePlugin(plugin, config))
	}
	return failed
}

func (installer *engine) wireOpenCodePlugin(plugin openCodePlugin, config string) error {
	path, binary := plugin.staging(installer.options.Home, config)
	current, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read OpenCode %s plugin %s: %w", plugin.name, path, err)
	}
	exists := err == nil
	if installer.options.Mode == ModeUninstall {
		if !exists {
			return nil
		}
		return installer.change("remove "+path, func() error { return os.Remove(path) })
	}
	want, err := plugin.body(binary)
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
		return plugin.stage(path, binary)
	})
}
