package installer

import (
	"path/filepath"
)

// PluginLogFallbackDir is the folder plugin writes its log rows under while
// claudelaunch.PluginLogDirEnv is unset, as the shared plugin-log library resolves it:
// home/.local/state/{plugin}/logs for every plugin, callmeter included.
func PluginLogFallbackDir(home, plugin string) string {
	return filepath.Join(home, ".local", "state", plugin, "logs")
}

// pluginLogDirDefault is the plugin log folder pfm sets when pfm.config's
// claude.env names none: pfm's own, holding nothing but plugin logs.
func pluginLogDirDefault(home string) string {
	return filepath.Join(home, ".local", "state", "pfm", "plugin-logs")
}
