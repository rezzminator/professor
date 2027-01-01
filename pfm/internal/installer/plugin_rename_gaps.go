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
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// PluginRenameGaps names every trace a renamed plugin's user still carries
// that install has not migrated: an old state folder, pfm.config.json at
// configPath still naming a retired plugin or an old variable (the retired
// lists' claudePlugins), and an old variable in the env of a Claude
// config dir's settings.json (dirs and the store of home), which install never rewrites. The old plugin id
// enabled and its log folders are judged by ClaudePluginGaps and
// RetiredClaudePluginGaps. A plugin named in ignored leaves no row. In the Professor clone (clone, "" for none) the
// old plugin's checkout left at plugins/{old name} after a pull crossing the
// rename is one too. A plugin in kept, which install keeps, leaves no state
// folder row. A file it cannot read is an error, never a clean answer.
func PluginRenameGaps(
	env paths.Env, home, clone, configPath string,
	dirs []string,
	claudePlugins map[string][]string,
	kept []KeptRetiredPlugin,
	ignored ...string,
) ([]ClaudePluginGap, error) {
	var gaps []ClaudePluginGap
	var failed error
	// A rename with an ignored plugin on either side leaves no row.
	skip := func(name string) bool { return slices.Contains(ignored, name) }
	skipRename := func(rename pluginRename) bool { return skip(rename.from) || skip(rename.to) }
	renames := slices.DeleteFunc(slices.Clone(pluginRenames), skipRename)
	listed := map[string][]string{}
	for successor, ids := range claudePlugins {
		if !skip(successor) {
			listed[successor] = slices.DeleteFunc(slices.Clone(ids), func(id string) bool {
				name, _, _ := strings.Cut(id, "@")
				return skip(name)
			})
		}
	}
	config := PluginRenameConfig(listed)
	// PluginRenameConfig maps every rename's env prefix.
	for _, rename := range pluginRenames {
		// A kept plugin reads its old variables only: they are no gap.
		if skipRename(rename) || keepsPluginName(kept, rename.from) {
			keepRenameEnv(&config, rename.from)
		}
	}
	for _, rename := range renames {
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
				Fix: "run pfm update: it moves the checkout out of the clone when it holds no change, unpushed commit or stash, " +
					"and otherwise says why it stays",
			})
		} else if !errors.Is(err, fs.ErrNotExist) {
			failed = errors.Join(failed, err)
		}
	}
	roots := paths.PluginStateRoots(env, home)
	for _, rename := range renames {
		if keepsPluginName(kept, rename.from) {
			continue
		}
		for _, root := range roots {
			old := filepath.Join(root, rename.from)
			if _, err := os.Lstat(old); err == nil {
				gaps = append(gaps, ClaudePluginGap{
					Problem: fmt.Sprintf(
						"%s was renamed %s but its state folder %s remains",
						rename.from,
						rename.to,
						old,
					),
					Fix: "run pfm install --yes: it merges it into " + filepath.Join(root, rename.to),
				})
			} else if !errors.Is(err, fs.ErrNotExist) {
				failed = errors.Join(failed, err)
			}
		}
	}
	if configPath != "" {
		_, changes, err := pfmconfig.PluginRenameMigration(configPath, config)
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
				if pfmconfig.RenamedEnvKey(key, config.EnvPrefixes) != key && !yield(key) {
					return
				}
			}
		})
		for _, key := range keys {
			successor := pfmconfig.RenamedEnvKey(key, config.EnvPrefixes)
			fix := "rename it " + successor + " there by hand"
			if !strings.HasPrefix(successor, pluginEnvPrefix("professor")) {
				fix += "; the plugin honours the old name until then"
			}
			gaps = append(gaps, ClaudePluginGap{
				Problem: fmt.Sprintf("%s sets %s in env, a renamed plugin's old variable", path, key),
				Fix:     fix,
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
