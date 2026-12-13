package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/globallink"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// claudePluginNames is the bare-name set of the Claude plugins the install
// enables. A source-fetched skill of one of these names may be withheld from a
// Claude config dir (claudePluginWithholding).
func claudePluginNames(plugins []pfmconfig.ClaudePlugin) map[string]bool {
	names := make(map[string]bool, len(plugins))
	for _, plugin := range plugins {
		names[plugin.Name()] = true
	}
	return names
}

// claudePluginWithholding reads configDir's real plugin state and returns the
// note withholding the source-fetched skill name from it, "" when the skill
// stays linked there: it is withheld only when plugins lists a plugin of that
// name and configDir's install record holds one (an existing installPath) that
// its settings.json enables (Claude refuses a plugin's command beside a skill
// of its name); a listed plugin skipped, failed, disabled or uninstalled leaves
// the skill linked. An unreadable record or settings returns its error.
func claudePluginWithholding(configDir, name string, plugins []pfmconfig.ClaudePlugin) (string, error) {
	if !claudePluginNames(plugins)[name] {
		return "", nil
	}
	record, err := claudeplugin.ReadInstalls(configDir)
	if err != nil {
		return "", err
	}
	var candidates []ClaudePluginTarget
	for id := range record {
		if (pfmconfig.ClaudePlugin{ID: id}).Name() == name {
			candidates = append(candidates, ClaudePluginTarget{Name: name, ID: id})
		}
	}
	if len(candidates) == 0 {
		return "", nil
	}
	settings, err := claudeplugin.ReadSettings(filepath.Join(configDir, "settings.json"))
	if err != nil {
		return "", err
	}
	missing, err := ClaudePluginsNotInstalled(configDir, candidates)
	if err != nil {
		return "", err
	}
	absent := make(map[string]bool, len(missing))
	for _, id := range missing {
		absent[id] = true
	}
	for index := range candidates {
		if id := candidates[index].ID; !absent[id] && pluginEnabled(settings, id) {
			return withheldSkillNote(id, configDir), nil
		}
	}
	return "", nil
}

// claudeSkillWithholding is claudePluginWithholding for a config dir's skills/
// dir; ~/.agents/skills, which no Claude reads, never withholds.
func (installer *engine) claudeSkillWithholding(dir, name string) (string, error) {
	if isAgentsSkillDir(installer.options.Home, dir) {
		return "", nil
	}
	return claudePluginWithholding(filepath.Dir(dir), name, installer.options.ClaudePlugins)
}

// agentsSkillDir is ~/.agents/skills, the one skill link dir no Claude reads.
func agentsSkillDir(home string) string { return filepath.Join(home, ".agents", "skills") }

func isAgentsSkillDir(home, dir string) bool {
	return paths.PhysicalPath(dir) == paths.PhysicalPath(agentsSkillDir(home))
}

func withheldSkillNote(id, configDir string) string {
	return "withheld from Claude: plugin " + id + " is installed and enabled in " + configDir
}

// sourceSkillLinkRetirement names why retireSkillSources removes a link
// resolving into skill name's store from dir, or "" when the link stays.
func (installer *engine) sourceSkillLinkRetirement(dir, name string, active map[string]bool) (string, error) {
	if !active[name] {
		return "unregistered source-fetched skill " + name, nil
	}
	note, err := installer.claudeSkillWithholding(dir, name)
	if note == "" || err != nil {
		return "", err
	}
	return "source-fetched skill " + name + " " + note, nil
}

// linkSourceFetchedSkill links a fetched skill's store into every link dir
// but a Claude config dir that withholds it (claudeSkillWithholding). There an
// entry under its name that is not pfm's store link, in the install's dir or
// one the ledger records, is the operator's reported conflict, left untouched
// (retireSkillSources took pfm's); an unreadable plugin state leaves the dir.
func (installer *engine) linkSourceFetchedSkill(name, store, storeRoot string) error {
	dirs := installer.skillSourceLinkDirs()
	linking := make(map[string]bool, len(dirs))
	for _, dir := range dirs {
		linking[paths.PhysicalPath(dir)] = true
	}
	recorded, failed := installer.claudeSkillLinkDirs()
	for _, dir := range recorded {
		if !linking[paths.PhysicalPath(dir)] {
			dirs = append(dirs, dir)
		}
	}
	for _, dir := range dirs {
		target := filepath.Join(dir, name)
		note, err := installer.claudeSkillWithholding(dir, name)
		switch {
		case err != nil:
			failed = errors.Join(failed, fmt.Errorf("skill %s in %s: plugin state unknown: %w", name, dir, err))
		case note == "" && linking[paths.PhysicalPath(dir)]:
			failed = errors.Join(failed, installer.wireSkillSourceLink(store, target, storeRoot))
		case note == "":
		default:
			installer.say("skill %s %s; not linked into %s", name, note, dir)
			entry, err := foreignSkillEntry(target, storeRoot)
			if err != nil {
				failed = errors.Join(failed, err)
			} else if entry != "" {
				installer.skip("CONFLICT " + target + ": " + entry + ", not ours; preserved (" +
					note + ", so Claude reads no skill of that name; remove it)")
			}
		}
	}
	return failed
}

// foreignSkillEntry names what sits at target when it is not pfm's: "" for
// nothing there or a link proven to resolve into the skill store.
func foreignSkillEntry(target, storeRoot string) (string, error) {
	if linked, ok := resolvedLink(target); ok {
		if withinGlobalSource(linked, storeRoot) {
			return "", nil
		}
		return "a link to " + linked, nil
	}
	info, err := os.Lstat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("inspect skill link %s: %w", target, err)
	case info.IsDir():
		return "a real directory", nil
	}
	return "a real file", nil
}

// claudeSkillLinkDirs is every Claude config dir's skills/ pfm links into: the
// install's own and each one the skill link ledger records, ~/.agents/skills
// left out.
func (installer *engine) claudeSkillLinkDirs() ([]string, error) {
	recorded, _, err := readSkillLinkLedger(installer.options.Home)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{paths.PhysicalPath(agentsSkillDir(installer.options.Home)): true}
	var dirs []string
	for _, dir := range append([]string{filepath.Join(installer.options.ConfigDir, "skills")}, recorded...) {
		if key := paths.PhysicalPath(dir); !seen[key] {
			seen[key] = true
			dirs = append(dirs, dir)
		}
	}
	return dirs, nil
}

// inspectSkillLinks classifies the skill's target in every link dir the way
// install builds it. A Claude dir withholding the skill (claudePluginWithholding)
// holds no link: pfm's store link still there is an ORPHAN install retires,
// any other entry a CONFLICT.
func inspectSkillLinks(
	status *SkillSourceStatus, home, storeRoot, store string, linkDirs []string, plugins []pfmconfig.ClaudePlugin,
) {
	for _, dir := range linkDirs {
		target := filepath.Join(dir, status.Name)
		note := ""
		if !isAgentsSkillDir(home, dir) {
			var err error
			if note, err = claudePluginWithholding(filepath.Dir(dir), status.Name, plugins); err != nil {
				status.State, status.Error = SkillSourceCheckFailed, err.Error()
				return
			}
		}
		if note != "" {
			status.Withheld = append(status.Withheld, note)
			if linked, ok := resolvedLink(target); ok && withinGlobalSource(linked, storeRoot) {
				status.Orphans = append(status.Orphans, target)
			} else if entry, err := foreignSkillEntry(target, storeRoot); err != nil {
				status.State, status.Error = SkillSourceCheckFailed, err.Error()
				return
			} else if entry != "" {
				status.Conflicts = append(status.Conflicts, target)
			}
			continue
		}
		state, _, err := globallink.ClassifyLink(target, store, storeRoot, globallink.Dir)
		if err != nil {
			status.State, status.Error = SkillSourceCheckFailed, err.Error()
			return
		}
		switch state {
		case globallink.Correct:
		case globallink.Copy:
			// A proven byte-equal copy: pfm install replaces it with the link itself.
			status.Copies = append(status.Copies, target)
		case globallink.Conflict:
			status.Conflicts = append(status.Conflicts, target)
		default:
			status.Missing = append(status.Missing, target)
		}
	}
	switch {
	case len(status.Missing) != 0:
		status.State = SkillSourceMissing
	case len(status.Orphans) != 0:
		status.State = SkillSourceOrphan
	case len(status.Conflicts) != 0:
		status.State = SkillSourceConflict
	case len(status.Copies) != 0:
		status.State = SkillSourceCopy
	}
}
