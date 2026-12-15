package config

// pluginRename is one claude.plugins entry's fate under a rename: kept as is
// (renamed == the entry's id), renamed, or dropped because its successor's plugin is listed.
type pluginRename struct {
	renamed string
	drop    bool
}

// planPluginRenames decides each of plugins under names. The list is by plugin
// name: a successor listed bare or as @professor is the same plugin, and a
// retired entry whose successor is listed anywhere, or renamed before it, goes.
// The one door of the file migration and of the plan an install makes.
func planPluginRenames(plugins []ClaudePlugin, names map[string]string) []pluginRename {
	listed := map[string]bool{}
	for _, plugin := range plugins {
		listed[plugin.Name()] = true
	}
	plan := make([]pluginRename, len(plugins))
	for index, plugin := range plugins {
		renamed := plugin.renamed(names)
		plan[index].renamed = renamed
		if renamed == plugin.ID {
			continue
		}
		if name := (ClaudePlugin{ID: renamed}).Name(); listed[name] {
			plan[index].drop = true
		} else {
			listed[name] = true
		}
	}
	return plan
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
	for index, step := range planPluginRenames(plugins, names) {
		if !step.drop {
			plugin := plugins[index]
			plugin.ID = step.renamed
			out = append(out, plugin)
		}
	}
	return out
}
