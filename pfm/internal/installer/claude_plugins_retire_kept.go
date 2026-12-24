package installer

import (
	"maps"
	"path/filepath"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
)

// retiredPluginPlanned and retiredPluginPlannedFix are why install keeps a
// retired id it still plans and the repair, its skip line's and doctor's.
const (
	// retiredSuccessorNotRunning keeps an id whose successor could be installed and does not run.
	retiredSuccessorNotRunning = "this install did not leave it installed and enabled"
	retiredPluginPlanned       = "claude.plugins or the source clone's marketplace still plans it"
	retiredPluginPlannedFix    = "drop it there or from claudePlugins in the retired lists"
)

// RetiredClaudePluginsPlanned splits ids (retired.Lists ClaudePluginsRetired)
// into those to retire and those build still plans (ClaudePluginTargets:
// claude.plugins and, on a checkout host, the source clone's marketplace).
func RetiredClaudePluginsPlanned(ids []string, build ClaudePluginBuild) (retire, planned []string) {
	targets := ClaudePluginTargets(build)
	for _, id := range ids {
		if slices.ContainsFunc(targets, func(target ClaudePluginTarget) bool { return target.ID == id }) {
			planned = append(planned, id)
		} else {
			retire = append(retire, id)
		}
	}
	return retire, planned
}

// KeptRetiredPlugin is a retired id install keeps this run: the successor it
// plans cannot be installed, for Reason, so retiring the id would leave neither.
type KeptRetiredPlugin struct{ ID, Successor, Reason string }

func (plugin KeptRetiredPlugin) why() string {
	return "its successor " + plugin.Successor + " cannot be installed: " + plugin.Reason
}

// keptRetiredPluginFix is the repair of a KeptRetiredPlugin, after its reason.
const keptRetiredPluginFix = "repair that, then " + ClaudePluginRepair + ": it retires this one"

// KeptRetiredClaudePlugins are the retired ids of successors (retired.Lists
// ClaudePlugins) still on this host, in the Claude store of home or one of
// dirs, whose successor build plans with no installable copy (a Fallback or an
// Undecided checkout) and does not already run. An id build plans itself is
// RetiredClaudePluginsPlanned's.
func KeptRetiredClaudePlugins(
	home string, dirs []string, successors map[string][]string, build ClaudePluginBuild,
) []KeptRetiredPlugin {
	return keptRetiredPlugins(home, dirs, successors, build, false)
}

// StayingRetiredClaudePlugins is what doctor reports and leaves alone: the
// KeptRetiredClaudePlugins and the ids of a successor that does not run, which
// an install keeps unless it gets that successor running.
func StayingRetiredClaudePlugins(
	home string, dirs []string, successors map[string][]string, build ClaudePluginBuild,
) []KeptRetiredPlugin {
	return keptRetiredPlugins(home, dirs, successors, build, true)
}

// keptRetiredPlugins is KeptRetiredClaudePlugins; ensured, set once this pass
// ran its plugin step, also keeps for every successor that step did not leave
// running (a failed install, a claude binary not resolved).
func keptRetiredPlugins(
	home string, dirs []string, successors map[string][]string, build ClaudePluginBuild, ensured bool,
) []KeptRetiredPlugin {
	dirs = retiredPluginDirs(home, dirs)
	targets := ClaudePluginTargets(build)
	var kept []KeptRetiredPlugin
	for index := range targets {
		target := &targets[index]
		reason := target.Fallback
		if target.Undecided != "" {
			reason = target.UndecidedNote()
		}
		// An install-only successor is kept disabled: the owner does not plan it.
		if !target.Own || target.InstallOnly || (reason == "" && !ensured) || pluginRuns(dirs, *target) {
			continue
		}
		if reason == "" {
			reason = retiredSuccessorNotRunning
		}
		for _, id := range successors[target.Name] {
			planned := slices.ContainsFunc(targets, func(other ClaudePluginTarget) bool { return other.ID == id })
			if !planned && retiredPluginOnHost(home, dirs, id) {
				kept = append(kept, KeptRetiredPlugin{ID: id, Successor: target.Name, Reason: reason})
			}
		}
	}
	return kept
}

// WaitingSuccessors takes out of targets each plugin whose submodule nobody
// initialised while the retired plugin it replaces is kept (kept): an update
// brings the submodule and never initialises it, so on a checkout host this is a
// warning naming the command, never the failure that rolls the update back.
func WaitingSuccessors(
	targets []ClaudePluginTarget, kept []KeptRetiredPlugin,
) (rest, waiting []ClaudePluginTarget) {
	for index := range targets {
		target := targets[index]
		if target.Uninitialised && slices.ContainsFunc(kept, func(plugin KeptRetiredPlugin) bool {
			return plugin.Successor == target.Name
		}) {
			waiting = append(waiting, target)
		} else {
			rest = append(rest, target)
		}
	}
	return rest, waiting
}

// withoutWaitingSuccessors is targets less the WaitingSuccessors, each named in a warning.
func (installer *engine) withoutWaitingSuccessors(
	targets []ClaudePluginTarget, build ClaudePluginBuild, successors map[string][]string,
) []ClaudePluginTarget {
	kept := KeptRetiredClaudePlugins(installer.options.Home, installer.claudePluginDirs(), successors, build)
	rest, waiting := WaitingSuccessors(targets, kept)
	for index := range waiting {
		gap := ClaudePluginFallbackGap(waiting[index])
		installer.warn("claude "+gap.Problem+" — "+gap.Fix+"; until then the plugin it replaces stays", nil)
	}
	return rest
}

// pluginRuns reports whether one of dirs has target enabled and installed. A
// record that cannot be read proves nothing.
func pluginRuns(dirs []string, target ClaudePluginTarget) bool {
	return slices.ContainsFunc(dirs, func(dir string) bool {
		document, err := claudeplugin.ReadSettings(filepath.Join(dir, claudeSettingsName))
		if err != nil || !pluginEnabled(document, target.ID) {
			return false
		}
		missing, err := ClaudePluginsNotInstalled(dir, []ClaudePluginTarget{target})
		return err == nil && len(missing) == 0
	})
}

// retiredPluginOnHost reports whether id leaves a trace to keep. A record that
// cannot be read counts as one: it may hold the id.
func retiredPluginOnHost(home string, dirs []string, id string) bool {
	traces, unread, err := retiredPluginTraces(dirs, retiredPluginTake([]string{id}))
	dev, devErr := retiredDevTraces(home, id)
	return len(traces) != 0 || len(unread) != 0 || len(dev) != 0 || err != nil || devErr != nil
}

// withoutKeptIDs is ids less the kept ones.
func withoutKeptIDs(ids []string, kept []KeptRetiredPlugin) []string {
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool {
		return slices.ContainsFunc(kept, func(plugin KeptRetiredPlugin) bool { return plugin.ID == id })
	})
}

// WithoutKeptRetired is successors less the kept ids: what a settings.json gap
// may still call retired.
func WithoutKeptRetired(successors map[string][]string, kept []KeptRetiredPlugin) map[string][]string {
	left := maps.Clone(successors)
	for successor, ids := range left {
		left[successor] = withoutKeptIDs(ids, kept)
	}
	return left
}

// keepsPluginName reports whether kept holds a plugin of the bare name, whose
// state folder then stays its own.
func keepsPluginName(kept []KeptRetiredPlugin, name string) bool {
	return slices.ContainsFunc(kept, func(plugin KeptRetiredPlugin) bool {
		return retiredPluginName(plugin.ID) == name
	})
}

// keptAfterPluginStep is keptRetiredPlugins as this pass stands: after an
// applied plugin step, a successor it did not leave running keeps its ids.
func (installer *engine) keptAfterPluginStep(
	successors map[string][]string, build ClaudePluginBuild,
) []KeptRetiredPlugin {
	return keptRetiredPlugins(installer.options.Home, installer.claudePluginDirs(), successors, build,
		installer.apply && installer.pluginsEnsured)
}

// keptRetiredPluginGaps is doctor's gap per kept id, naming why it stays.
func keptRetiredPluginGaps(kept []KeptRetiredPlugin) (gaps []ClaudePluginGap) {
	for _, plugin := range kept {
		gap := ClaudePluginGap{
			Problem: "plugin " + plugin.ID + " is retired but kept: " + plugin.why(), Fix: keptRetiredPluginFix,
		}
		if plugin.Reason == retiredSuccessorNotRunning {
			gap.Problem = "plugin " + plugin.ID + " is retired but kept: its successor " + plugin.Successor +
				" is not installed and enabled"
			gap.Fix = ClaudePluginRepair + ": it installs " + plugin.Successor + " and retires this one once " +
				plugin.Successor + " runs; while " + plugin.Successor + " does not run it keeps this one, and what " +
				"it prints for " + plugin.Successor + " says why"
		}
		gaps = append(gaps, gap)
	}
	return gaps
}

// keepingCopies is take without the install records and the copies: a settings
// file nobody could read may still enable them.
func (take claudePluginTake) keepingCopies() claudePluginTake {
	take.edits = slices.DeleteFunc(slices.Clone(take.edits), func(edit claudeRecordEdit) bool {
		return edit.member == claudePlugins
	})
	take.copies = func(string) ([]string, error) { return nil, nil }
	return take
}

// retiredTraceFix is the repair of a retired plugin's traces: install keeps its
// records and copies while a file of unread stands.
func retiredTraceFix(unread []error) string {
	fix := ClaudePluginRepair + " removes every trace of it"
	if len(unread) != 0 {
		return "repair or remove the unreadable file first, then " + fix
	}
	return fix
}
