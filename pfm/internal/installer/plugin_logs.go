package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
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

// ensurePluginLogDir checks the plugin log directory is absolute and makes it
// when absent; a failure is a FAIL row of the claude.env step.
func (installer *engine) ensurePluginLogDir(logDir string) error {
	if !filepath.IsAbs(logDir) {
		return installer.fail(fmt.Errorf("%s must be absolute: %q", claudelaunch.PluginLogDirEnv, logDir))
	}
	info, err := os.Stat(logDir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := installer.change(
			"ensure plugin log directory "+logDir,
			func() error { return os.MkdirAll(logDir, 0o700) },
		); err != nil {
			return installer.fail(fmt.Errorf("create plugin log directory %s: %w", logDir, err))
		}
	case err != nil:
		return installer.fail(fmt.Errorf("inspect plugin log directory %s: %w", logDir, err))
	case !info.IsDir():
		return installer.fail(fmt.Errorf("plugin log directory %s is not a directory", logDir))
	}
	return nil
}
