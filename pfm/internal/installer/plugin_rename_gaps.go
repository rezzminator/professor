package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// PluginRenameGaps names every trace a renamed plugin's user still carries
// that install has not migrated: an old state folder, pfm.config.json at
// configPath still naming a retired plugin or an old variable (the retired
// lists' claudePlugins), and an old variable in the env of a Claude
// config dir's settings.json (dirs and the store of home), which install never rewrites. The old plugin id
// enabled and its log folders are judged by ClaudePluginGaps and
// RetiredClaudePluginGaps. In the Professor clone (clone, "" for none) the
// old plugin's checkout left at plugins/{old name} after a pull crossing the
// rename is one too. A file it cannot read is an error, never a clean answer.
func PluginRenameGaps(
	home, clone, configPath string,
	dirs []string,
	claudePlugins map[string][]string,
) ([]ClaudePluginGap, error) {
	var gaps []ClaudePluginGap
	var failed error
	for _, rename := range pluginRenames {
		if clone == "" {
			break
		}
		checkout := filepath.Join(clone, "plugins", rename.from)
		if _, err := os.Lstat(checkout); err == nil {
			gaps = append(gaps, ClaudePluginGap{
				Problem: fmt.Sprintf(
					"%s was renamed %s but its old checkout %s is still in the clone",
					rename.from,
					rename.to,
					checkout,
				),
				Fix: "run /pfm:update, which moves a clean retired checkout aside, or move it out of the clone by hand",
			})
		} else if !errors.Is(err, fs.ErrNotExist) {
			failed = errors.Join(failed, err)
		}
	}
	for _, rename := range pluginRenames {
		old := pluginStateDir(home, rename.from)
		if _, err := os.Lstat(old); err == nil {
			gaps = append(gaps, ClaudePluginGap{
				Problem: fmt.Sprintf("%s was renamed %s but its state folder %s remains", rename.from, rename.to, old),
				Fix:     "run pfm install --yes: it merges it into " + pluginStateDir(home, rename.to),
			})
		} else if !errors.Is(err, fs.ErrNotExist) {
			failed = errors.Join(failed, err)
		}
	}
	if configPath != "" {
		_, changes, err := pfmconfig.PluginRenameMigration(configPath, PluginRenameConfig(claudePlugins))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			failed = errors.Join(failed, err)
		case len(changes) > 0:
			gaps = append(gaps, ClaudePluginGap{
				Problem: configPath + " still names renamed plugins: " + strings.Join(changes, "; "),
				Fix:     "run pfm install --yes: it renames them, keeping a backup",
			})
		}
	}
	for _, path := range pluginRenameSettingsFiles(home, dirs) {
		_, document, err := readSettingsForEdit(path)
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		env, _ := document["env"].(map[string]any)
		keys := slices.Sorted(func(yield func(string) bool) {
			for key := range env {
				if renamedEnvName(key) != "" && !yield(key) {
					return
				}
			}
		})
		for _, key := range keys {
			gaps = append(gaps, ClaudePluginGap{
				Problem: fmt.Sprintf("%s sets %s in env, a renamed plugin's old variable", path, key),
				Fix: fmt.Sprintf(
					"rename it %s there by hand; the plugin honours the old name until then",
					renamedEnvName(key),
				),
			})
		}
	}
	return gaps, failed
}

// pluginRenameSettingsFiles is each settings file, settings.json and
// settings.local.json, of each account dir that can hold a renamed plugin's old env key.
func pluginRenameSettingsFiles(home string, dirs []string) []string {
	var files []string
	for _, dir := range retiredPluginDirs(home, dirs) {
		files = append(files, filepath.Join(dir, "settings.json"), filepath.Join(dir, "settings.local.json"))
	}
	return files
}

// renamedEnvName is a renamed plugin's old variable's new name; "" for any other variable.
func renamedEnvName(key string) string {
	for _, rename := range pluginRenames {
		if rest, ok := strings.CutPrefix(key, pluginEnvPrefix(rename.from)); ok {
			return pluginEnvPrefix(rename.to) + rest
		}
	}
	return ""
}
