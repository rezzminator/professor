package installer

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// settleClaudePluginSettings applies the settings.json edits that follow an own
// plugin's install: an install-only plugin set off, then its retired ids. The
// first that fails goes to fail and ends them.
func (installer *engine) settleClaudePluginSettings(
	run *claudePluginRun,
	target *ClaudePluginTarget,
	fail func(error),
) {
	// settle runs one planned settings.json edit, reporting whether the next may follow.
	settle := func(message string, edit func() error, err error) bool {
		if err == nil && message != "" {
			err = installer.change(message, edit)
		}
		if err != nil {
			fail(err)
		}
		return err == nil
	}
	if settle(planInstallOnlyDisable(run.settingsPath, target)) {
		settle(planRetiredPluginDisable(
			run.settingsPath,
			target,
			run.retiredPlugins[target.Name],
			availableBackup(
				filepath.Join(configBackupDir(installer.options.Home), claudeSettingsName),
				installer.stamp,
			),
		))
	}
}

// planRetiredPluginDisable plans the settings.json edit that retires each of
// retired, the retired lists' plugin ids of target's name (retired.Lists
// ClaudePlugins): each enabled one set false in enabledPlugins,
// and the plugin's pluginConfigs settled on target.ID alone (retireConfigs).
// It returns "" when none is enabled, no entry needs settling or the file is
// absent. The edit writes through a settings.json symlink and keeps every
// number exactly; one that moves or drops pluginConfigs, the user's own
// options, first copies the file to backup, which the message names.
func planRetiredPluginDisable(
	path string, target *ClaudePluginTarget, retired []string, backup string,
) (string, func() error, error) {
	if len(retired) == 0 {
		return "", nil, nil
	}
	raw, document, err := readSettingsForEdit(path)
	if err != nil || document == nil {
		return "", nil, err
	}
	disabled := disableRetiredPlugins(document, retired)
	carried, dropped := retireConfigs(document, target, retired)
	if len(disabled) == 0 && len(dropped) == 0 {
		return "", nil, nil
	}
	kept := ""
	if len(dropped) != 0 {
		kept = " (original kept as " + backup + ")"
	}
	message := "settle the pluginConfigs of " + target.Name + " on " + target.ID + " in " + path + kept + ": one entry per plugin"
	if len(disabled) != 0 {
		message = "disable " + strings.Join(disabled, ", ") + " in " + path + kept +
			": retired, " + target.ID + " replaces it"
	}
	if carried != "" {
		message += "; copy the pluginConfigs of " + carried + " to " + target.ID
	}
	if len(dropped) != 0 {
		message += "; drop the pluginConfigs of " + strings.Join(dropped, ", ")
	}
	write := writeSettingsDocument(path, raw, document, func(fresh map[string]any) error {
		disableRetiredPlugins(fresh, retired)
		retireConfigs(fresh, target, retired)
		return nil
	})
	if len(dropped) == 0 {
		return message, write, nil
	}
	return message, func() error {
		file, _, err := settingsEditTarget(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(backup), 0o700); err != nil {
			return fmt.Errorf("create %s: %w", filepath.Dir(backup), err)
		}
		if err := copyBackup(file, backup); err != nil {
			return fmt.Errorf("back up %s: %w", file, err)
		}
		return write()
	}, nil
}

// disableRetiredPlugins sets every enabled id of retired false in document's
// enabledPlugins and names them.
func disableRetiredPlugins(document map[string]any, retired []string) []string {
	enabled, _ := document["enabledPlugins"].(map[string]any)
	var disabled []string
	for _, id := range retired {
		if enabled[id] == true {
			enabled[id] = false
			disabled = append(disabled, id)
		}
	}
	return disabled
}

// retiredConfigIDs are the ids of retired holding a pluginConfigs entry,
// which target's retirement leaves to target.ID alone, in carry order. Claude
// Code reads one options entry per plugin name and the plugin warns on every
// further one ("consolidate duplicate entries"), so none of them may remain
// beside target.ID's.
func retiredConfigIDs(document map[string]any, target *ClaudePluginTarget, retired []string) []string {
	configs, _ := document["pluginConfigs"].(map[string]any)
	var ids []string
	for _, id := range retired {
		if _, ok := configs[id]; ok && id != target.ID {
			ids = append(ids, id)
		}
	}
	return ids
}

// retireConfigs settles pluginConfigs on target.ID. Its own values win,
// then the retired ids fill missing values in the manifest's order. It names
// the id copied whole (if any) and the ids dropped.
func retireConfigs(
	document map[string]any,
	target *ClaudePluginTarget,
	retired []string,
) (carried string, dropped []string) {
	ids := retiredConfigIDs(document, target, retired)
	if len(ids) == 0 {
		return "", nil
	}
	configs, _ := document["pluginConfigs"].(map[string]any)
	for _, id := range ids {
		name := id
		if current, kept := configs[target.ID]; !kept {
			carried = id
			configs[target.ID] = configs[id]
		} else if !reflect.DeepEqual(configs[id], current) {
			mergeRetiredPluginConfig(current, configs[id])
			name += " (differs)"
		}
		delete(configs, id)
		dropped = append(dropped, name)
	}
	return carried, dropped
}

// mergeRetiredPluginConfig fills missing fields without changing the saved
// value of any option, including an option whose value is itself an object.
func mergeRetiredPluginConfig(current, old any) {
	kept, _ := current.(map[string]any)
	if kept == nil {
		return
	}
	retired, _ := old.(map[string]any)
	for key, value := range retired {
		existing, set := kept[key]
		if !set {
			kept[key] = value
			continue
		}
		if key != "options" {
			continue
		}
		options, _ := existing.(map[string]any)
		if options == nil {
			continue
		}
		saved, _ := value.(map[string]any)
		for option, value := range saved {
			if _, set := options[option]; !set {
				options[option] = value
			}
		}
	}
}
