package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// pluginRename is one plugin of ours renamed in place: its state folder
// (under the conventional or XDG state root), its plugin log folder
// ({PLUGIN_LOG_DIR}/{name}) and its environment variables ({NAME}_*) move to
// the successor's names. The retired lists file from@professor under to
// (TestPluginRenamesAreRetired).
type pluginRename struct {
	from, to   string
	envAliases map[string]string // old option suffix → successor's option suffix
}

const professorPluginName = "professor"

var pluginRenames = []pluginRename{
	{from: "cache-live-control", to: professorPluginName, envAliases: map[string]string{"AGENTS_TTL": "SUBAGENT_TTL"}},
	{from: "cache-keepwarm", to: professorPluginName, envAliases: map[string]string{"AGENTS_TTL": "SUBAGENT_TTL"}},
	{from: "forward-compaction", to: "handoff-compaction"},
	{from: "auto-effort", to: "thinking-harder"},
}

// pluginEnvPrefix is a plugin's variable prefix: its name in upper snake case, then "_".
func pluginEnvPrefix(name string) string {
	return strings.ToUpper(strings.ReplaceAll(name, "-", "_")) + "_"
}

// pluginStateDir is the folder a plugin of ours keeps its state in.
func pluginStateDir(home, name string) string {
	return filepath.Join(paths.DefaultPluginStateRoot(home), name)
}

// renamedPluginTo is the successor of a renamed plugin's old name; "" for any other.
func renamedPluginTo(name string) string {
	for _, rename := range pluginRenames {
		if rename.from == name {
			return rename.to
		}
	}
	return ""
}

// PluginRenameConfig is what install renames in pfm.config.json: each retired
// professor plugin's bare name to its successor's (the retired lists'
// claudePlugins, retired), and each renamed plugin's variable prefix. The
// variables of any other retired name were never read by the successor: its
// prefix maps to itself, so AUTO_EFFORT_CONTROL_* is not taken for AUTO_EFFORT_*.
func PluginRenameConfig(retired map[string][]string) pfmconfig.PluginRenames {
	renames := pfmconfig.PluginRenames{Names: map[string]string{}, EnvPrefixes: map[string]string{}}
	for successor, ids := range retired {
		for _, id := range ids {
			name, marketplace, _ := strings.Cut(id, "@")
			if marketplace == pfmconfig.ProfessorMarketplace && name != successor {
				renames.Names[name] = successor
				renames.EnvPrefixes[pluginEnvPrefix(name)] = pluginEnvPrefix(name)
			}
		}
	}
	for _, rename := range pluginRenames {
		from, to := pluginEnvPrefix(rename.from), pluginEnvPrefix(rename.to)
		renames.EnvPrefixes[from] = to
		for old, successor := range rename.envAliases {
			renames.EnvPrefixes[from+old] = to + successor
		}
	}
	return renames
}

// keepRenameEnv leaves the values a retained plugin still reads alone.
func keepRenameEnv(renames *pfmconfig.PluginRenames, name string) {
	prefix := pluginEnvPrefix(name)
	for key := range renames.EnvPrefixes {
		if strings.HasPrefix(key, prefix) {
			delete(renames.EnvPrefixes, key)
		}
	}
}

// configBackupDir is where install keeps the pfm.config.json and settings.json it rewrote, aged out by expireStateBackups.
func configBackupDir(home string) string {
	return filepath.Join(home, ".local", "state", "pfm", "config-backups")
}

// migrateRenamedPlugins carries a renamed plugin's user over, each step a
// change row that a second install finds done: pfm.config.json's
// claude.plugins entries and variables take the successor's names, the file
// backed up first (migrateRenamedConfig), and this install plans those names
// whatever the write did. The old state folders merge in mergeRenamedStates,
// the plugin log folders in retirePluginLogDirs, where every retired plugin's
// folders are judged. With the retired lists unread nothing is renamed: the old
// plugin stays enabled, and it reads its old variables only.
func (installer *engine) migrateRenamedPlugins() error {
	lists, err := installer.retiredLists()
	if err != nil {
		return nil //nolint:nilerr // A failed read is deferred once by Run.
	}
	renames := PluginRenameConfig(lists.ClaudePlugins)
	options := &installer.options
	options.ClaudePlugins = pfmconfig.RenamedClaudePlugins(options.ClaudePlugins, renames.Names)
	installer.keepOldVariables(&renames, lists.ClaudePlugins)
	failed := installer.migrateRenamedConfig(renames)
	options.ClaudeEnv, _ = pfmconfig.RenamedEnv(options.ClaudeEnv, renames.EnvPrefixes, pfmconfig.KeyClaudeEnv)
	if env, ok := options.ClaudeSettings["env"].(map[string]any); ok {
		settings := maps.Clone(options.ClaudeSettings)
		settings["env"], _ = pfmconfig.RenamedEnv(env, renames.EnvPrefixes, "claude.settings.env")
		options.ClaudeSettings = settings
	}
	return failed
}

// keepOldVariables drops from renames the env prefix of each renamed plugin
// install keeps: that plugin reads its old variables only. With the plugin list
// unread nothing is retired, so no variable is renamed.
func (installer *engine) keepOldVariables(renames *pfmconfig.PluginRenames, successors map[string][]string) {
	build, err := installer.claudePluginBuild() // the retire step names an unread list
	if err != nil {
		renames.EnvPrefixes = nil
		return
	}
	kept := KeptRetiredClaudePlugins(installer.options.Home, installer.claudePluginDirs(), successors, build)
	for _, rename := range pluginRenames {
		if keepsPluginName(kept, rename.from) {
			keepRenameEnv(renames, rename.from)
		}
	}
}

// mergeRenamedStates merges each renamed plugin's old state folder into the
// successor's (mergePluginDir), once the planned plugins are final. A plugin
// install keeps (KeptRetiredClaudePlugins) keeps its folder.
func (installer *engine) mergeRenamedStates() error {
	lists, listsErr := installer.retiredLists()
	build, buildErr := installer.claudePluginBuild()
	if listsErr != nil || buildErr != nil {
		return nil // each is reported elsewhere; with either unread no plugin is retired, so no folder moves
	}
	roots := paths.PluginStateRoots(installer.env(), installer.options.Home)
	kept := installer.keptAfterPluginStep(lists.ClaudePlugins, build)
	var failed error
	for _, rename := range pluginRenames {
		if keepsPluginName(kept, rename.from) {
			continue
		}
		for _, root := range roots {
			old, target := filepath.Join(root, rename.from), filepath.Join(root, rename.to)
			failed = errors.Join(failed, installer.mergeRenamedDir(old, target, rename))
		}
	}
	return failed
}

// migrateRenamedConfig rewrites pfm.config.json for renames, the original
// copied into configBackupDir first. An absent file has nothing to migrate; one
// that cannot be read or parsed fails the step.
func (installer *engine) migrateRenamedConfig(renames pfmconfig.PluginRenames) error {
	path := installer.options.ConfigPath
	if path == "" || (!installer.apply && installer.options.ConfigSeed != "") {
		return nil // no file, or one this install seeds from the example, which names no retired plugin
	}
	content, changes, err := pfmconfig.PluginRenameMigration(path, renames)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return installer.fail(fmt.Errorf("plan the plugin renames: %w", err))
	}
	if len(changes) == 0 {
		return nil
	}
	return installer.rewriteConfig(path, "migrate renamed plugins", strings.Join(changes, "; "), content)
}

// rewriteConfig writes content over the machine pfm.config.json at path
// through one change row, "{verb} in {path} (original kept as {backup}):
// {detail}", the original copied into configBackupDir first.
func (installer *engine) rewriteConfig(path, verb, detail string, content []byte) error {
	backup := availableBackup(
		filepath.Join(configBackupDir(installer.options.Home), pfmconfig.FileName),
		installer.stamp,
	)
	err := installer.change(
		verb+" in "+path+" (original kept as "+backup+"): "+detail,
		func() error {
			if err := os.MkdirAll(filepath.Dir(backup), 0o700); err != nil {
				return fmt.Errorf("create %s: %w", filepath.Dir(backup), err)
			}
			if err := copyBackup(path, backup); err != nil {
				return fmt.Errorf("back up %s to %s: %w", path, backup, err)
			}
			return atomicfile.Write(path, content, 0o600)
		},
	)
	if err != nil {
		return installer.fail(fmt.Errorf("%s in %s: %w", verb, path, err))
	}
	return nil
}
