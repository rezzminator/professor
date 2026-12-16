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
)

// pluginRename is one plugin of ours renamed in place: its state folder
// ({home}/.local/state/{name}), its plugin log folder ({PLUGIN_LOG_DIR}/{name})
// and its environment variables ({NAME}_*) move to the successor's names. The
// retired lists file from@professor under to (TestPluginRenamesAreRetired); the
// plugin itself migrates the same folders at load by the same rules
// (mergePluginDir), for a user without pfm.
type pluginRename struct{ from, to string }

var pluginRenames = []pluginRename{{from: "forward-compaction", to: "handoff-compaction"}}

// pluginEnvPrefix is a plugin's variable prefix: its name in upper snake case, then "_".
func pluginEnvPrefix(name string) string {
	return strings.ToUpper(strings.ReplaceAll(name, "-", "_")) + "_"
}

// pluginStateDir is the folder a plugin of ours keeps its state in.
func pluginStateDir(home, name string) string { return filepath.Join(home, ".local", "state", name) }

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
// claudePlugins, retired), and each renamed plugin's variable prefix.
func PluginRenameConfig(retired map[string][]string) pfmconfig.PluginRenames {
	renames := pfmconfig.PluginRenames{Names: map[string]string{}, EnvPrefixes: map[string]string{}}
	for successor, ids := range retired {
		for _, id := range ids {
			name, marketplace, _ := strings.Cut(id, "@")
			if marketplace == pfmconfig.ProfessorMarketplace && name != successor {
				renames.Names[name] = successor
			}
		}
	}
	for _, rename := range pluginRenames {
		renames.EnvPrefixes[pluginEnvPrefix(rename.from)] = pluginEnvPrefix(rename.to)
	}
	return renames
}

// configBackupDir is where install keeps the pfm.config.json it rewrote, aged out by expireStateBackups.
func configBackupDir(home string) string {
	return filepath.Join(home, ".local", "state", "pfm", "config-backups")
}

// migrateRenamedPlugins carries a renamed plugin's user over, each step a
// change row that a second install finds done: pfm.config.json's
// claude.plugins entries and variables take the successor's names, the file
// backed up first (migrateRenamedConfig), and this install plans those names
// whatever the write did; then each old state folder merges into the
// successor's (mergePluginDir). The plugin log folders merge in
// retirePluginLogDirs, where every retired plugin's folders are judged.
func (installer *engine) migrateRenamedPlugins() error {
	lists, _ := installer.retiredLists() // A failed read is deferred once by Run.
	renames := PluginRenameConfig(lists.ClaudePlugins)
	failed := installer.migrateRenamedConfig(renames)
	options := &installer.options
	options.ClaudePlugins = pfmconfig.RenamedClaudePlugins(options.ClaudePlugins, renames.Names)
	options.ClaudeEnv, _ = pfmconfig.RenamedEnv(options.ClaudeEnv, renames.EnvPrefixes, pfmconfig.KeyClaudeEnv)
	if env, ok := options.ClaudeSettings["env"].(map[string]any); ok {
		settings := maps.Clone(options.ClaudeSettings)
		settings["env"], _ = pfmconfig.RenamedEnv(env, renames.EnvPrefixes, "claude.settings.env")
		options.ClaudeSettings = settings
	}
	for _, rename := range pluginRenames {
		old, target := pluginStateDir(
			installer.options.Home,
			rename.from,
		), pluginStateDir(
			installer.options.Home,
			rename.to,
		)
		failed = errors.Join(failed, installer.mergeRenamedDir(old, target, rename))
	}
	return failed
}

// migrateRenamedConfig rewrites pfm.config.json for renames, the original
// copied into configBackupDir first. An absent file has nothing to migrate; one
// that cannot be read or parsed fails the step.
func (installer *engine) migrateRenamedConfig(renames pfmconfig.PluginRenames) error {
	path := installer.options.MCPConfigPath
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

// mergeRenamedDir merges a renamed plugin's old folder into its successor's
// through one change row; a folder that is not there is nothing to do, and a
// link or file there is a failure naming it, never a quiet skip.
func (installer *engine) mergeRenamedDir(old, target string, rename pluginRename) error {
	info, err := os.Lstat(old)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return installer.fail(fmt.Errorf("plugin rename %s → %s: %w", rename.from, rename.to, err))
	}
	if !info.IsDir() {
		return installer.fail(fmt.Errorf("plugin rename %s → %s: %s is not a directory; move it to %s by hand",
			rename.from, rename.to, old, target))
	}
	if err := installer.change("merge "+old+" into "+target+" ("+rename.from+" is now "+rename.to+")", func() error {
		return mergePluginDir(old, target)
	}); err != nil {
		return installer.fail(fmt.Errorf("plugin rename %s → %s: merge %s into %s: %w",
			rename.from, rename.to, old, target, err))
	}
	return nil
}

// mergePluginDir moves the folder old to target: renamed when target is
// absent; else each entry target lacks moves in, a folder both hold merges the
// same way, a *.jsonl log both hold becomes old's lines then target's, and any
// other entry both hold stays target's (the newer); then old goes. The
// plugin's own migration at load (src/rename.ts) follows the same rules.
func mergePluginDir(old, target string) error {
	if _, err := os.Lstat(target); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return fmt.Errorf("create %s: %w", filepath.Dir(target), err)
		}
		return os.Rename(old, target)
	} else if err != nil {
		return err
	}
	if err := mergePluginEntries(old, target); err != nil {
		return err
	}
	return os.RemoveAll(old)
}

func mergePluginEntries(old, target string) error {
	entries, err := os.ReadDir(old)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		from, to := filepath.Join(old, entry.Name()), filepath.Join(target, entry.Name())
		info, err := os.Lstat(to)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			err = os.Rename(from, to)
		case err != nil:
		case entry.IsDir() && info.IsDir():
			err = mergePluginEntries(from, to)
		case strings.HasSuffix(entry.Name(), ".jsonl") && entry.Type().IsRegular() && info.Mode().IsRegular():
			err = concatPluginLog(from, to, info.Mode().Perm())
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// concatPluginLog writes from's lines, then those of to not already among them,
// over to: a journal rewritten whole by a still-loaded old plugin repeats its
// lines, so no line is stored twice.
func concatPluginLog(from, to string, mode fs.FileMode) error {
	older, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	newer, err := os.ReadFile(to)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var merged []byte
	for _, data := range [][]byte{older, newer} {
		for _, line := range strings.SplitAfter(string(data), "\n") {
			text := strings.TrimSuffix(line, "\n")
			if line == "" || seen[text] {
				continue
			}
			seen[text] = true
			merged = append(merged, text+"\n"...)
		}
	}
	return atomicfile.Write(to, merged, mode)
}
