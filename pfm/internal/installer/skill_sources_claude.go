package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/globallink"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// claudePluginNames is the bare-name set of the Claude plugins the install
// enables. A source-fetched skill of one of these names is withheld from every
// Claude config dir: the plugin replaces it there (Claude refuses a plugin's
// command beside a skill of its name), so it links into ~/.agents/skills
// alone, which Codex and OpenCode read.
func claudePluginNames(plugins []pfmconfig.ClaudePlugin) map[string]bool {
	names := make(map[string]bool, len(plugins))
	for _, plugin := range plugins {
		names[plugin.Name()] = true
	}
	return names
}

// agentsSkillDir is ~/.agents/skills, the one skill link dir no Claude reads.
func agentsSkillDir(home string) string { return filepath.Join(home, ".agents", "skills") }

func isAgentsSkillDir(home, dir string) bool {
	return paths.PhysicalPath(dir) == paths.PhysicalPath(agentsSkillDir(home))
}

func withheldSkillNote(name string) string {
	return "withheld from Claude: plugin " + name + " is enabled"
}

// sourceSkillLinkRetirement names why retireSkillSources removes a link
// resolving into skill name's store from dir, or "" when the link stays.
func (installer *engine) sourceSkillLinkRetirement(dir, name string, active map[string]bool) string {
	switch {
	case !active[name]:
		return "unregistered source-fetched skill " + name
	case claudePluginNames(installer.options.ClaudePlugins)[name] && !isAgentsSkillDir(installer.options.Home, dir):
		return "source-fetched skill " + name + " " + withheldSkillNote(name)
	}
	return ""
}

// linkSourceFetchedSkill links a fetched skill's store into every link dir; a
// withheld skill into ~/.agents/skills alone, an entry under its name in a
// Claude config dir that is not pfm's store link reported as the operator's
// conflict and left untouched (retireSkillSources already took pfm's).
func (installer *engine) linkSourceFetchedSkill(name, store, storeRoot string) error {
	var failed error
	if !claudePluginNames(installer.options.ClaudePlugins)[name] {
		for _, target := range installer.skillSourceLinkTargets(name) {
			failed = errors.Join(failed, installer.wireSkillSourceLink(store, target, storeRoot))
		}
		return failed
	}
	agents := agentsSkillDir(installer.options.Home)
	installer.say("skill %s %s; linked into %s alone", name, withheldSkillNote(name), agents)
	failed = installer.wireSkillSourceLink(store, filepath.Join(agents, name), storeRoot)
	dirs, err := installer.claudeSkillLinkDirs()
	if err != nil {
		return errors.Join(failed, err)
	}
	for _, dir := range dirs {
		target := filepath.Join(dir, name)
		entry, err := foreignSkillEntry(target, storeRoot)
		if err != nil {
			failed = errors.Join(failed, err)
		} else if entry != "" {
			installer.skip("CONFLICT " + target + ": " + entry + ", not ours; preserved (" +
				withheldSkillNote(name) + ", so Claude reads no skill of that name; remove it)")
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
// install builds it. A withheld skill's Claude dirs hold no link: pfm's store
// link still there is an ORPHAN install retires, any other entry a CONFLICT.
func inspectSkillLinks(status *SkillSourceStatus, home, storeRoot, store string, linkDirs []string, withheld bool) {
	status.Withheld = withheld
	for _, dir := range linkDirs {
		target := filepath.Join(dir, status.Name)
		if withheld && !isAgentsSkillDir(home, dir) {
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
