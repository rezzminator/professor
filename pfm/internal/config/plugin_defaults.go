package config

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

// MissingClaudePlugins is each of names, bare plugin names, that plugins
// lists in no form (bare or name@marketplace), each entry read under its
// successor's name when renames (PluginRenames.Names) retired it; in names'
// order, each once.
func MissingClaudePlugins(plugins []ClaudePlugin, names []string, renames map[string]string) []string {
	listed := map[string]bool{}
	for _, plugin := range plugins {
		listed[ClaudePlugin{ID: plugin.renamed(renames)}.Name()] = true
	}
	var missing []string
	for _, name := range names {
		if !listed[name] && !slices.Contains(missing, name) {
			missing = append(missing, name)
		}
	}
	return missing
}

// DefaultPluginsAddition plans the installer's addition to the machine file at
// path: each of names an explicit claude.plugins lists in no form
// (MissingClaudePlugins) is appended as a bare name. A file leaving
// claude.plugins unset or null runs on the default list and needs none. added
// names each one; none leaves content nil. A file that cannot be read or
// parsed is an error, never "nothing to do"; an absent one wraps
// fs.ErrNotExist.
func DefaultPluginsAddition(
	path string,
	names []string,
	renames map[string]string,
) (content []byte, added []string, err error) {
	top, claude, err := readClaudeSection(path, "the default plugins")
	if err != nil {
		return nil, nil, err
	}
	value := claude["plugins"]
	if len(value) == 0 || jsonNull(value) {
		return nil, nil, nil
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(value, &entries); err != nil {
		return nil, nil, fmt.Errorf("config %s: %s: %w", path, KeyClaudePlugins, err)
	}
	plugins := make([]ClaudePlugin, 0, len(entries))
	for index, entry := range entries {
		plugin, err := decodeClaudePlugin(entry)
		if err != nil {
			return nil, nil, fmt.Errorf("config %s: %s[%d] %w", path, KeyClaudePlugins, index, err)
		}
		plugins = append(plugins, plugin)
	}
	if len(plugins) == 0 {
		return nil, nil, nil // an explicit empty list opts out of every plugin
	}
	added = MissingClaudePlugins(plugins, names, renames)
	if len(added) == 0 {
		return nil, nil, nil
	}
	for _, name := range added {
		encoded, err := json.Marshal(name)
		if err != nil {
			return nil, nil, fmt.Errorf("encode config %s: %w", path, err)
		}
		entries = append(entries, encoded)
	}
	if claude["plugins"], err = json.Marshal(entries); err != nil {
		return nil, nil, fmt.Errorf("encode config %s: %w", path, err)
	}
	if content, err = encodeClaudeSection(path, top, claude); err != nil {
		return nil, nil, err
	}
	return content, added, nil
}

// claudeSection is the machine file's section every claude.* key lives in.
var claudeSection, _, _ = strings.Cut(KeyClaudeEnv, ".")

// readClaudeSection reads the machine file at path for an install rewrite
// (purpose names it): its top-level keys and its claude section's. A file that
// cannot be read or parsed is an error; an absent one wraps fs.ErrNotExist.
func readClaudeSection(path, purpose string) (top, claude map[string]json.RawMessage, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("read config %s for %s: %w", path, purpose, err)
	}
	top = map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, nil, configJSONError(path, err)
	}
	claude = map[string]json.RawMessage{}
	if section := top[claudeSection]; len(section) != 0 && !jsonNull(section) {
		if err := json.Unmarshal(section, &claude); err != nil {
			return nil, nil, fmt.Errorf("config %s: claude: %w", path, err)
		}
	}
	return top, claude, nil
}

// encodeClaudeSection is the machine file's content with claude as its claude section.
func encodeClaudeSection(path string, top, claude map[string]json.RawMessage) ([]byte, error) {
	section, err := json.Marshal(claude)
	if err != nil {
		return nil, fmt.Errorf("encode config %s: %w", path, err)
	}
	top[claudeSection] = section
	content, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode config %s: %w", path, err)
	}
	return append(content, '\n'), nil
}
