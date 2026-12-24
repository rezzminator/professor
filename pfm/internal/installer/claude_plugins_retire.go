package installer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// retireClaudePlugins removes every trace of each plugin id the retired lists
// retire, with a successor or without (retired.Lists ClaudePluginsRetired), from the Claude
// store and every config dir install covers, each physical file once: its
// enabledPlugins key in settings.json and settings.local.json, enabled or not
// (an emptied member goes too; a settings.local.json that cannot be read is a skip row,
// retiredPluginLocalUnread, and keeps every install record and copy), its installed_plugins.json
// entries, Claude's cache copy and data dir, then its entry and copy in the local professor
// marketplace (retireDevMarketplaceCopies), then its folder under each plugin log folder
// (retirePluginLogDirs). Another id of the same bare name is the owner's and stays. A dir that
// fails keeps its copies and costs no other dir; the log folders wait until every dir is clean.
//
// An id the install still plans (RetiredClaudePluginsPlanned) is a plugin in use, and one whose
// successor cannot be installed stays for this run (KeptRetiredClaudePlugins): each stays,
// named, and so does every id when the plan cannot be read.
// It runs after the plugin step, so an id goes only once its successor runs.
func (installer *engine) retireClaudePlugins() error {
	lists, _ := installer.retiredLists() // A failed read is deferred once by Run.
	retiredIDs := lists.ClaudePluginsRetired()
	if len(retiredIDs) == 0 {
		return nil
	}
	build, err := installer.claudePluginBuild()
	if err != nil {
		installer.skip("claude plugins: no retired plugin removed — the planned plugin list is unread, " +
			"so a retired id may still be in use: " + err.Error())
		return nil
	}
	ids, planned := RetiredClaudePluginsPlanned(retiredIDs, build)
	for _, id := range planned {
		installer.skip("claude plugins: retired plugin " + id + " kept — " + retiredPluginPlanned + "; " +
			retiredPluginPlannedFix)
	}
	kept := installer.keptAfterPluginStep(lists.ClaudePlugins, build)
	for _, plugin := range kept {
		installer.skip("claude plugins: retired plugin " + plugin.ID + " kept — " + plugin.why() + " — " +
			keptRetiredPluginFix)
	}
	if ids = withoutKeptIDs(ids, kept); len(ids) == 0 {
		return nil
	}
	dirs := retiredPluginDirs(installer.options.Home, installer.claudePluginDirs())
	take := retiredPluginTake(ids)
	_, unread, _ := retiredPluginTraces(dirs, take) // the take below meets every failure again
	if len(unread) != 0 {
		take = take.keepingCopies()
	}
	seen := map[string]bool{}
	var failed error
	for _, dir := range dirs {
		if err := installer.takeClaudePluginDir(dir, seen, take); err != nil {
			failed = errors.Join(failed, installer.pluginStepFailure(dir, err))
		}
	}
	if failed != nil {
		return failed
	}
	if len(unread) == 0 {
		failed = installer.retireDevMarketplaceCopies(ids)
	}
	return errors.Join(failed, installer.retirePluginLogDirs(dirs, ids))
}

// retiredPluginLocalUnread is install's skip row and doctor's gap for a
// settings.local.json that cannot be read or parsed: pfm's only business in
// that file is retiring a plugin, so it never fails an install (or rolls an
// update back) over it, as an unread Herdr plugin registry does not.
const retiredPluginLocalUnread = "pfm only retires plugins there, so the file stays as it is; " +
	"every retired plugin's install record and copies stay too, so one it enables keeps working, " +
	"until the file reads and pfm install --yes runs again"

// retiredPluginDirs is dirs with the Claude store of home added last, where
// doctor looks first: a retired plugin's records there are traces too.
func retiredPluginDirs(home string, dirs []string) []string {
	if home == "" {
		return dirs
	}
	if store := ClaudeStore(home); !slices.Contains(dirs, store) {
		dirs = append(slices.Clone(dirs), store)
	}
	return dirs
}

// retiredPluginTake is the take-back of ids: their keys in the enabledPlugins
// of settings.json and settings.local.json and in installed_plugins.json, then
// their copies (retiredPluginCopies). Doctor's retiredPluginTraces reads the same.
// A settings.local.json that cannot be read stays, named (retiredPluginLocalUnread).
func retiredPluginTake(ids []string) claudePluginTake {
	retiredID := func(key string) bool { return slices.Contains(ids, key) }
	return claudePluginTake{
		edits: []claudeRecordEdit{
			{file: claudeSettingsName, member: claudeEnabledPlugins, ours: retiredID, dropEmpty: true},
			{
				file: claudeLocalSettingsName, member: claudeEnabledPlugins, ours: retiredID, dropEmpty: true,
				unread: retiredPluginLocalUnread,
			},
			{file: filepath.Join(claudePlugins, "installed_plugins.json"), member: claudePlugins, ours: retiredID},
		},
		copies: func(dir string) ([]string, error) { return retiredPluginCopies(dir, ids) },
		within: []string{claudePluginCopies, "data"},
	}
}

// retiredPluginTraces names each record of dirs holding one of take's keys
// ("{member} in {path}") and each of its copies on disk, each physical path
// once; a record an edit with unread set cannot read is returned in unread,
// as install skips it, and leaves that dir's copies judged.
func retiredPluginTraces(dirs []string, take claudePluginTake) (traces []string, unread []error, failed error) {
	seen := map[string]bool{}
	for _, dir := range dirs {
		unjudged := false // a record that cannot be read leaves its copies unjudged
		for _, edit := range take.edits {
			path := filepath.Join(dir, edit.file)
			physical := paths.PhysicalPath(path)
			if seen[physical] {
				continue
			}
			seen[physical] = true
			_, document, err := readSettingsForEdit(path)
			if err != nil && edit.unread != "" {
				unread = append(unread, err)
				continue
			}
			if err != nil {
				failed, unjudged = errors.Join(failed, err), true
				continue
			}
			if keys, _ := edit.held(document); len(keys) != 0 {
				traces = append(traces, edit.member+" in "+path)
			}
		}
		if unjudged {
			continue
		}
		copies, err := take.copies(dir)
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		for _, path := range copies {
			physical := paths.PhysicalPath(path)
			if path == "" || seen[physical] {
				continue
			}
			seen[physical] = true
			if _, err := os.Lstat(path); err == nil {
				traces = append(traces, path)
			} else if !errors.Is(err, fs.ErrNotExist) {
				failed = errors.Join(failed, err) // the *PathError names path
			}
		}
	}
	return traces, unread, failed
}

// retiredPluginsOnHost holds true for each retired plugin id found on the host:
// open chats still run it.
func (installer *engine) retiredPluginsOnHost(successors map[string][]string) map[string]bool {
	dirs := retiredPluginDirs(installer.options.Home, installer.claudePluginDirs())
	found := map[string]bool{}
	for _, ids := range successors {
		for _, id := range ids {
			// the retirement's take reports what cannot be read
			traces, _, _ := retiredPluginTraces(dirs, retiredPluginTake([]string{id}))
			found[id] = len(traces) != 0
		}
	}
	return found
}

// RetiredClaudePluginGaps names, per id of ids (retired.Lists
// ClaudePluginsRetired), every trace retireClaudePlugins removes that is still
// in the Claude store of home or one of dirs, each physical path once: a record
// holding its key, a copy on disk, its entry and copy in the local professor
// marketplace (retiredDevTraces), and under the first id of its name its
// plugin log folder. A record that cannot be read is an error beside the gaps
// found elsewhere, never an answer.
//
// An id build still plans (RetiredClaudePluginsPlanned) is one gap naming
// where, never judged by its traces: install keeps it. So is one whose
// successor, its key in successors, cannot be installed (KeptRetiredClaudePlugins).
func RetiredClaudePluginGaps(
	home string, dirs, ids []string, successors map[string][]string, build ClaudePluginBuild,
) ([]ClaudePluginGap, error) {
	ids, planned := RetiredClaudePluginsPlanned(ids, build)
	var gaps []ClaudePluginGap
	for _, id := range planned {
		gaps = append(gaps, ClaudePluginGap{
			Problem: "plugin " + id + " is retired but " + retiredPluginPlanned,
			Fix:     retiredPluginPlannedFix,
		})
	}
	kept := StayingRetiredClaudePlugins(home, dirs, successors, build)
	gaps = append(gaps, keptRetiredPluginGaps(kept)...)
	ids = withoutKeptIDs(ids, kept)
	dirs = retiredPluginDirs(home, dirs)
	// a kept folder is no trace: install leaves it
	folders, _, failed := retiredPluginLogFolders(home, ManagedRoot(home), dirs, ids)
	var unreadGaps []ClaudePluginGap
	for _, id := range ids {
		traces, unread, err := retiredPluginTraces(dirs, retiredPluginTake([]string{id}))
		failed = errors.Join(failed, err)
		for _, cause := range unread {
			gap := ClaudePluginGap{
				Problem: cause.Error() + ", so pfm cannot tell whether it still enables a retired plugin",
				Fix:     "repair or remove that file, then " + ClaudePluginRepair,
			}
			if !slices.Contains(unreadGaps, gap) {
				unreadGaps = append(unreadGaps, gap)
			}
		}
		dev, err := retiredDevTraces(home, id)
		failed = errors.Join(failed, err)
		traces = append(traces, dev...)
		if found, ok := folders[retiredPluginName(id)]; ok {
			traces = append(traces, found...)
			delete(folders, retiredPluginName(id))
		}
		if len(traces) != 0 {
			gaps = append(gaps, ClaudePluginGap{
				Problem: "plugin " + id + " is retired but still on this host: " +
					strings.Join(traces, ", "),
				Fix: retiredTraceFix(unread),
			})
		}
	}
	return append(gaps, unreadGaps...), failed
}
