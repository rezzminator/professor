package config

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

// PluginRenames is what a plugin rename changes in a machine file: Names maps a
// retired bare plugin name to its successor's (claude.plugins), EnvPrefixes a
// retired variable prefix to its successor's (claude.env, claude.settings.env).
type PluginRenames struct {
	Names       map[string]string
	EnvPrefixes map[string]string
}

// PluginRenameMigration plans the installer's rewrite of the machine file at
// path for renamed plugins: each claude.plugins entry naming a retired name,
// bare or {name}@{marketplace}, takes its successor's name, or goes when the
// successor is listed already; each claude.env and claude.settings.env key
// under a retired prefix takes the successor's prefix, its value kept, or goes
// when the successor's key is set, which wins. changes names each edit; none
// leaves content nil. A file that cannot be read or parsed is an error, never
// "nothing to do"; an absent one wraps fs.ErrNotExist.
func PluginRenameMigration(path string, renames PluginRenames) (content []byte, changes []string, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("read config %s for the plugin renames: %w", path, err)
	}
	top := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, nil, configJSONError(path, err)
	}
	name, _, _ := strings.Cut(KeyClaudeEnv, ".") // the section every claude.* key lives in
	claude := map[string]json.RawMessage{}
	if section := top[name]; len(section) != 0 && !jsonNull(section) {
		if err := json.Unmarshal(section, &claude); err != nil {
			return nil, nil, fmt.Errorf("config %s: claude: %w", path, err)
		}
	}
	plan := func(key string, edit func(json.RawMessage) (json.RawMessage, []string, error)) error {
		value := claude[key]
		if len(value) == 0 || jsonNull(value) {
			return nil
		}
		edited, made, err := edit(value)
		if err != nil {
			return fmt.Errorf("config %s: claude.%s: %w", path, key, err)
		}
		if len(made) != 0 {
			claude[key] = edited
			changes = append(changes, made...)
		}
		return nil
	}
	if err := plan("plugins", func(value json.RawMessage) (json.RawMessage, []string, error) {
		return renamePluginEntries(value, renames.Names)
	}); err != nil {
		return nil, nil, err
	}
	if err := plan("env", func(value json.RawMessage) (json.RawMessage, []string, error) {
		return renameEnvObject(value, renames.EnvPrefixes, KeyClaudeEnv)
	}); err != nil {
		return nil, nil, err
	}
	if err := plan("settings", func(value json.RawMessage) (json.RawMessage, []string, error) {
		settings := map[string]json.RawMessage{}
		if err := json.Unmarshal(value, &settings); err != nil {
			return nil, nil, err
		}
		env := settings["env"]
		if len(env) == 0 || jsonNull(env) {
			return value, nil, nil
		}
		edited, made, err := renameEnvObject(env, renames.EnvPrefixes, "claude.settings.env")
		if err != nil || len(made) == 0 {
			return value, nil, err
		}
		settings["env"] = edited
		out, err := json.Marshal(settings)
		return out, made, err
	}); err != nil {
		return nil, nil, err
	}
	if len(changes) == 0 {
		return nil, nil, nil
	}
	if top[name], err = json.Marshal(claude); err != nil {
		return nil, nil, fmt.Errorf("encode config %s: %w", path, err)
	}
	if content, err = json.MarshalIndent(top, "", "  "); err != nil {
		return nil, nil, fmt.Errorf("encode config %s: %w", path, err)
	}
	return append(content, '\n'), changes, nil
}

// renamePluginEntries renames each claude.plugins entry naming a key of names.
func renamePluginEntries(value json.RawMessage, names map[string]string) (json.RawMessage, []string, error) {
	var entries []json.RawMessage
	if err := json.Unmarshal(value, &entries); err != nil {
		return nil, nil, err
	}
	listed := map[string]bool{}
	for _, entry := range entries {
		if plugin, err := decodeClaudePlugin(entry); err == nil {
			listed[plugin.ID] = true
		}
	}
	var kept []json.RawMessage
	var changes []string
	for index, entry := range entries {
		plugin, err := decodeClaudePlugin(entry)
		if err != nil {
			return nil, nil, fmt.Errorf("[%d] %w", index, err)
		}
		renamed := plugin.renamed(names)
		switch {
		case renamed == plugin.ID:
			kept = append(kept, entry)
		case listed[renamed]:
			changes = append(changes, KeyClaudePlugins+": "+plugin.ID+" dropped ("+renamed+" is listed)")
		default:
			out, err := renamedPluginEntry(entry, renamed)
			if err != nil {
				return nil, nil, fmt.Errorf("[%d] %w", index, err)
			}
			kept = append(kept, out)
			listed[renamed] = true
			changes = append(changes, KeyClaudePlugins+": "+plugin.ID+" → "+renamed)
		}
	}
	if len(changes) == 0 {
		return value, nil, nil
	}
	out, err := json.Marshal(kept)
	return out, changes, err
}

// renamedPluginEntry is entry, a string or an {"id","source"} object, under id.
func renamedPluginEntry(entry json.RawMessage, id string) (json.RawMessage, error) {
	if strings.HasPrefix(strings.TrimSpace(string(entry)), "\"") {
		return json.Marshal(id)
	}
	object := map[string]json.RawMessage{}
	if err := json.Unmarshal(entry, &object); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(id)
	if err != nil {
		return nil, err
	}
	object["id"] = encoded
	return json.Marshal(object)
}

// renamed is the plugin's id with its name renamed by names, its marketplace kept.
func (plugin ClaudePlugin) renamed(names map[string]string) string {
	successor, retired := names[plugin.Name()]
	if !retired {
		return plugin.ID
	}
	if plugin.Bare() {
		return successor
	}
	return successor + "@" + plugin.Marketplace()
}

// RenamedClaudePlugins is plugins with each retired name renamed as
// PluginRenameMigration renames the file, so an install plans what it wrote.
func RenamedClaudePlugins(plugins []ClaudePlugin, names map[string]string) []ClaudePlugin {
	out := make([]ClaudePlugin, 0, len(plugins))
	for _, plugin := range plugins {
		plugin.ID = plugin.renamed(names)
		if !slices.ContainsFunc(out, func(kept ClaudePlugin) bool { return kept.ID == plugin.ID }) {
			out = append(out, plugin)
		}
	}
	return out
}

// renameEnvObject renames the keys of one env object (label names it).
func renameEnvObject(
	value json.RawMessage,
	prefixes map[string]string,
	label string,
) (json.RawMessage, []string, error) {
	env := map[string]json.RawMessage{}
	if err := json.Unmarshal(value, &env); err != nil {
		return nil, nil, err
	}
	renamed, changes := RenamedEnv(env, prefixes, label)
	if len(changes) == 0 {
		return value, nil, nil
	}
	out, err := json.Marshal(renamed)
	return out, changes, err
}

// RenamedEnv is env with each key under a retired prefix moved to its
// successor's prefix, the value kept; when the successor's key is set too, it
// wins and the retired key goes. changes names each edit, label first.
func RenamedEnv[V any](env map[string]V, prefixes map[string]string, label string) (map[string]V, []string) {
	out := make(map[string]V, len(env))
	var changes []string
	for _, key := range sortedKeys(env) {
		successor := renamedEnvKey(key, prefixes)
		if successor == key {
			out[key] = env[key]
			continue
		}
		if _, set := env[successor]; set {
			changes = append(changes, label+": "+key+" dropped ("+successor+" is set)")
			continue
		}
		out[successor] = env[key]
		changes = append(changes, label+": "+key+" → "+successor)
	}
	return out, changes
}

// renamedEnvKey is key under its successor's prefix, or key when no retired prefix starts it.
func renamedEnvKey(key string, prefixes map[string]string) string {
	for retired, successor := range prefixes {
		if rest, found := strings.CutPrefix(key, retired); found {
			return successor + rest
		}
	}
	return key
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
