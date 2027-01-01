package installer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/retired"
)

// OfferedDefaultPluginsPath is this host's record of every default Claude
// plugin install has offered: a JSON list of bare names. A default missing
// from an explicit claude.plugins and not in it is added once; one the user
// removes after that stays removed.
func OfferedDefaultPluginsPath(home string) string {
	return filepath.Join(pluginStateDir(home, "pfm"), "offered-default-plugins.json")
}

// defaultPluginsBeforeRecord is the defaults that shipped before the offered
// record existed (before god-speed joined): a host with no record was already
// on them, so an explicit claude.plugins that omits one did so on purpose.
var defaultPluginsBeforeRecord = []string{
	"cache-live-control", "forward-compaction", "auto-effort", "engine-sync", "flights", "professor",
}

// readOfferedDefaultPlugins is the record at OfferedDefaultPluginsPath, or
// defaultPluginsBeforeRecord when there is none, each name as renames maps it
// (a default offered under its old name was offered); a record that cannot be
// read or parsed is an error.
func readOfferedDefaultPlugins(home string, renames map[string]string) ([]string, error) {
	path := OfferedDefaultPluginsPath(home)
	raw, err := os.ReadFile(path)
	var names []string
	switch {
	case errors.Is(err, fs.ErrNotExist):
		names = slices.Clone(defaultPluginsBeforeRecord)
	case err != nil:
		return nil, fmt.Errorf("read the offered default plugins: %w", err)
	default:
		if err := json.Unmarshal(raw, &names); err != nil {
			return nil, fmt.Errorf("parse the offered default plugins %s: %w", path, err)
		}
	}
	offered := names[:0]
	for _, name := range names {
		if successor, renamed := renames[name]; renamed {
			name = successor
		}
		if !slices.Contains(offered, name) {
			offered = append(offered, name)
		}
	}
	return offered, nil
}

// defaultPluginNames is each DefaultClaudePlugins name as this host plans it:
// a renamed one under its successor (renames), a retired one left out.
func defaultPluginNames(lists retired.Lists, renames map[string]string) []string {
	gone := lists.ClaudePluginsRetired()
	var names []string
	for _, plugin := range pfmconfig.DefaultClaudePlugins() {
		name := plugin.Name()
		if successor, renamed := renames[name]; renamed {
			name = successor
		}
		if !slices.Contains(gone, name+"@"+pfmconfig.ProfessorMarketplace) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// unofferedDefaultPlugins is each of the host's defaults not in its record.
func unofferedDefaultPlugins(
	home string,
	lists retired.Lists,
	renames map[string]string,
) (offer, offered []string, err error) {
	offered, err = readOfferedDefaultPlugins(home, renames)
	if err != nil {
		return nil, nil, err
	}
	for _, name := range defaultPluginNames(lists, renames) {
		if !slices.Contains(offered, name) {
			offer = append(offer, name)
		}
	}
	return offer, offered, nil
}

// offerDefaultPlugins adds each default plugin an explicit claude.plugins
// lacks and this host was never offered to pfm.config.json, backed up first,
// and plans it; then records every default as offered, only once the config
// is written. A host on the default list gains nothing in its file and is
// recorded the same, its row saying none was added, so a list it sets later
// keeps a default it leaves out.
func (installer *engine) offerDefaultPlugins() error {
	lists, err := installer.retiredLists()
	if err != nil {
		return nil // Run defers the failed read once; without the lists a renamed entry would read as missing.
	}
	home := installer.options.Home
	renames := PluginRenameConfig(lists.ClaudePlugins).Names
	offer, offered, err := unofferedDefaultPlugins(home, lists, renames)
	if err != nil {
		return installer.fail(fmt.Errorf("default plugins: %w", err))
	}
	added, err := installer.addDefaultPlugins(offer, renames)
	if err != nil {
		return err
	}
	options := &installer.options
	for _, name := range pfmconfig.MissingClaudePlugins(options.ClaudePlugins, added, renames) {
		options.ClaudePlugins = append(options.ClaudePlugins, pfmconfig.ClaudePlugin{ID: name})
	}
	if len(offer) == 0 {
		return nil
	}
	record := slices.Sorted(slices.Values(append(slices.Clone(offered), offer...)))
	path := OfferedDefaultPluginsPath(home)
	message := "record the default plugins offered to this host in " + path + ": " + strings.Join(offer, ", ")
	if len(added) == 0 {
		message += " (none added to " + pfmconfig.KeyClaudePlugins + ")"
	}
	err = installer.change(
		message,
		func() error {
			content, err := json.Marshal(record)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
			}
			return atomicfile.Write(path, append(content, '\n'), 0o600)
		},
	)
	if err != nil {
		return installer.fail(fmt.Errorf("record the offered default plugins in %s: %w", path, err))
	}
	return nil
}

// addDefaultPlugins adds each of offer an explicit claude.plugins in the
// machine file lacks (pfmconfig.DefaultPluginsAddition) through
// rewriteConfig, naming the opt-out; added is each one, planned whatever the
// write did unless it failed. No file, or one this install seeds from the
// example, which lists every default, has nothing to add.
func (installer *engine) addDefaultPlugins(offer []string, renames map[string]string) ([]string, error) {
	path := installer.options.ConfigPath
	if len(offer) == 0 || path == "" || (!installer.apply && installer.options.ConfigSeed != "") {
		return nil, nil
	}
	content, added, err := pfmconfig.DefaultPluginsAddition(path, offer, renames)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, installer.fail(fmt.Errorf("plan the default plugins: %w", err))
	}
	if len(added) == 0 {
		return nil, nil
	}
	detail := pfmconfig.KeyClaudePlugins + ": added " + strings.Join(added, ", ") +
		", new defaults this host was never offered; to opt out, remove a name from " +
		pfmconfig.KeyClaudePlugins + ": it is not added again"
	if err := installer.rewriteConfig(path, "add new default plugins", detail, content); err != nil {
		return nil, err
	}
	return added, nil
}

// DefaultPluginGaps names each default plugin pfm.config.json at configPath
// leaves out of an explicit claude.plugins that this host (home) was never
// offered: pfm install adds it once. One the user removed after the offer is
// their choice, no gap. A file or record that cannot be read is an error.
func DefaultPluginGaps(home, configPath string, lists retired.Lists) ([]ClaudePluginGap, error) {
	if configPath == "" {
		return nil, nil
	}
	renames := PluginRenameConfig(lists.ClaudePlugins).Names
	offer, _, err := unofferedDefaultPlugins(home, lists, renames)
	if err != nil || len(offer) == 0 {
		return nil, err
	}
	_, added, err := pfmconfig.DefaultPluginsAddition(configPath, offer, renames)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	gaps := make([]ClaudePluginGap, 0, len(added))
	for _, name := range added {
		gaps = append(gaps, ClaudePluginGap{
			Problem: "default plugin " + name + " is missing from " + pfmconfig.KeyClaudePlugins + " in " +
				configPath + " and was never offered to this host",
			Fix: "run pfm install --yes: it adds it once; remove it from " + pfmconfig.KeyClaudePlugins +
				" afterwards to opt out",
		})
	}
	return gaps, nil
}
