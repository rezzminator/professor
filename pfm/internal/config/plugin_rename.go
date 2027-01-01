package config

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// PluginRenames is what a plugin rename changes in a machine file: Names maps a
// retired bare plugin name to its successor's (claude.plugins), EnvPrefixes a
// retired variable prefix (ending in "_") or exact key to its successor's
// (claude.env, claude.settings.env).
type PluginRenames struct {
	Names       map[string]string
	EnvPrefixes map[string]string
}

// PluginRenameMigration plans the installer's rewrite of the machine file at
// path for renamed plugins: each claude.plugins entry naming a retired name,
// bare or {name}@{marketplace}, takes its successor's name, or goes when the
// successor is listed already; each envs, claude.env and claude.settings.env key
// under a retired prefix takes the successor's prefix, its value kept, or goes
// when the successor's key is set, which wins. changes names each edit; none
// leaves content nil. A file that cannot be read or parsed is an error, never
// "nothing to do"; an absent one wraps fs.ErrNotExist.
func PluginRenameMigration(path string, renames PluginRenames) (content []byte, changes []string, err error) {
	top, claude, err := readClaudeSection(path, "the plugin renames")
	if err != nil {
		return nil, nil, err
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
	if envs := top[KeyEnvs]; len(envs) != 0 && !jsonNull(envs) {
		edited, made, err := renameEnvObject(envs, renames.EnvPrefixes, KeyEnvs)
		if err != nil {
			return nil, nil, fmt.Errorf("config %s: %s: %w", path, KeyEnvs, err)
		}
		top[KeyEnvs] = edited
		changes = append(changes, made...)
	}
	if len(changes) == 0 {
		return nil, nil, nil
	}
	if content, err = encodeClaudeSection(path, top, claude); err != nil {
		return nil, nil, err
	}
	return content, changes, nil
}

// renamePluginEntries renames each claude.plugins entry naming a key of names.
func renamePluginEntries(value json.RawMessage, names map[string]string) (json.RawMessage, []string, error) {
	var entries []json.RawMessage
	if err := json.Unmarshal(value, &entries); err != nil {
		return nil, nil, err
	}
	plugins := make([]ClaudePlugin, 0, len(entries))
	for index, entry := range entries {
		plugin, err := decodeClaudePlugin(entry)
		if err != nil {
			return nil, nil, fmt.Errorf("[%d] %w", index, err)
		}
		plugins = append(plugins, plugin)
	}
	var kept []json.RawMessage
	var changes []string
	for index, step := range planPluginRenames(plugins, names) {
		plugin := plugins[index]
		switch {
		case step.renamed == plugin.ID:
			kept = append(kept, entries[index])
		case step.drop:
			changes = append(changes, KeyClaudePlugins+": "+plugin.ID+" dropped ("+step.renamed+" is listed)")
		default:
			out, err := renamedPluginEntry(entries[index], step.renamed)
			if err != nil {
				return nil, nil, fmt.Errorf("[%d] %w", index, err)
			}
			kept = append(kept, out)
			changes = append(changes, KeyClaudePlugins+": "+plugin.ID+" → "+step.renamed)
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
// successor's prefix, the value kept. A set successor key wins over any old
// key, and a prefix rename wins over an older exact alias. changes names each
// edit, label first.
func RenamedEnv[V any](env map[string]V, prefixes map[string]string, label string) (map[string]V, []string) {
	out := make(map[string]V, len(env))
	var changes []string
	move := func(key, successor string) {
		_, set := env[successor]
		_, moved := out[successor]
		if set || moved {
			changes = append(changes, label+": "+key+" dropped ("+successor+" is set)")
			return
		}
		out[successor] = env[key]
		changes = append(changes, label+": "+key+" → "+successor)
	}
	var aliases []string
	for _, key := range sortedKeys(env) {
		successor := RenamedEnvKey(key, prefixes)
		switch _, alias := prefixes[key]; {
		case successor == key:
			out[key] = env[key]
		case alias && !strings.HasSuffix(key, "_"):
			aliases = append(aliases, key)
		default:
			move(key, successor)
		}
	}
	for _, key := range aliases {
		move(key, prefixes[key])
	}
	return out, changes
}

// RenamedEnvKey renames an exact retired key or uses the longest matching retired prefix.
func RenamedEnvKey(key string, prefixes map[string]string) string {
	if exact, ok := prefixes[key]; ok {
		return exact
	}
	longest := ""
	for retired := range prefixes {
		if strings.HasSuffix(retired, "_") && strings.HasPrefix(key, retired) && len(retired) > len(longest) {
			longest = retired
		}
	}
	return prefixes[longest] + strings.TrimPrefix(key, longest)
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
