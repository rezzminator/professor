package installer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

// A release build takes its plugins from a marketplace, a third party's plugin
// comes from one on every build, and Claude Code keeps
// each at the version it recorded: an enabled one moves only when
// `claude plugin update` is asked to.

// claudeMarketplaceVersion is the version id's marketplace serves, read from
// the listing Claude Code keeps on disk; "" when the listing does not say. Only
// a plugin listed by a path inside the marketplace says: its plugin.json
// version, else the entry's. Any other source is versioned where it is fetched
// from, which an entry's version does not override.
func claudeMarketplaceVersion(configDir, id string) (string, error) {
	name, marketplace, _ := strings.Cut(id, "@")
	_, known, err := claudeplugin.ReadKnownMarketplaces(configDir)
	if err != nil {
		return "", err
	}
	location := known[marketplace].InstallLocation
	if info, err := os.Stat(location); err != nil || !info.IsDir() {
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("read marketplace %s: %w", marketplace, err)
		}
		return "", nil
	}
	manifest, found, err := claudeplugin.ReadMarketplace(location)
	if err != nil || !found {
		return "", err
	}
	for _, entry := range manifest.Plugins {
		source, isPath := entry.Source.(string)
		if entry.Name != name || !isPath {
			continue
		}
		version, err := ClaudePluginCheckoutVersion(filepath.Join(location, source))
		if errors.Is(err, fs.ErrNotExist) || err == nil && version == "" {
			return entry.Version, nil
		}
		return version, err
	}
	return "", nil
}

// recordedVersions is the version each (scope, project dir) pfm can reach
// records, keyed as updateClaudePluginEntries reports what moved.
func recordedVersions(id string, entries []claudeplugin.Install) map[[2]string]string {
	versions := map[[2]string]string{}
	for _, entry := range entries {
		if dir, repair := claudePluginScopeDir(id, "update", entry); repair == "" {
			versions[[2]string{entry.Scope, dir}] = entry.Version
		}
	}
	return versions
}

// uncounted is the step of a marketplace refresh that is no change by itself: a
// second install, which moves no plugin, reports none.
func (installer *engine) uncounted(
	run *claudePluginRun,
	target *ClaudePluginTarget,
) func(string, func() error) error {
	return func(_ string, action func() error) error {
		if !installer.apply {
			_, marketplace, _ := strings.Cut(target.ID, "@")
			installer.ok("claude plugin marketplace " + marketplace + " in " + run.dir +
				": the install refreshes it before comparing versions")
			return nil
		}
		return action()
	}
}

// claudeMarketplaceAddCommand is the command that makes a marketplace known to Claude.
func claudeMarketplaceAddCommand(binary, source string) []string {
	return []string{binary, claudePluginCommand, claudeMarketplaceCommand, "add", source}
}

// addClaudePluginMarketplace adds the marketplace of a third party's plugin from
// its entry's source.
func (installer *engine) addClaudePluginMarketplace(
	ctx context.Context,
	run *claudePluginRun,
	target *ClaudePluginTarget,
) error {
	add := claudeMarketplaceAddCommand(run.binary, target.Source)
	return installer.change(fmt.Sprintf("run %s=%s %s", claudeConfigDirEnv, run.dir, shellCommandLine(add...)),
		func() error {
			return installer.runClaudePluginCommand(ctx, add,
				deps.RunOptions{Env: pluginCommandEnvironment(run.dir)})
		})
}

// updateReleasedClaudePlugin brings every install record entry of an enabled
// plugin taken from a marketplace to the version that
// marketplace serves, its listing refreshed first. An entry at the version a
// refreshed listing shows runs nothing; a listing that shows none, or could not
// be refreshed, leaves the answer to `claude plugin update`, reported as a
// change only when the record moved. An applied update is read back.
func (installer *engine) updateReleasedClaudePlugin(
	ctx context.Context,
	run *claudePluginRun,
	target *ClaudePluginTarget,
) error {
	record, err := claudeplugin.ReadInstalls(run.dir)
	if err != nil {
		return err
	}
	entries := record[target.ID]
	if len(entries) == 0 {
		return nil
	}
	_, marketplace, _ := strings.Cut(target.ID, "@")
	// A marketplace Claude Code no longer knows, with no source to add it from,
	// serves no version and takes no update. An unreadable record cannot say so.
	if known, err := claudeplugin.KnownMarketplaceNames(run.dir); err == nil && !known[marketplace] {
		if target.NeedsKnownMarketplace() {
			installer.skip(fmt.Sprintf("claude plugin %s in %s not updated: marketplace %s is not known to Claude Code",
				target.ID, run.dir, marketplace))
			return nil
		}
		if !target.Own && run.resolveErr == nil {
			// Ours was added by repointClaudePluginMarketplace.
			if err := installer.addClaudePluginMarketplace(ctx, run, target); err != nil {
				return err
			}
		}
	}
	if run.resolveErr == nil {
		installer.refreshClaudePluginMarketplace(ctx, run, target, installer.uncounted(run, target))
	}
	want := ""
	if run.refreshed[marketplace] == nil {
		if want, err = claudeMarketplaceVersion(run.dir, target.ID); err != nil {
			installer.warn(fmt.Sprintf("claude plugin %s in %s: marketplace version unread: %v",
				target.ID, run.dir, err), err)
			want = ""
		}
	}
	var behind []claudeplugin.Install
	for _, entry := range entries {
		if want == "" || entry.Version != want {
			behind = append(behind, entry)
		}
	}
	if len(behind) == 0 {
		return nil
	}
	why := func(entry claudeplugin.Install) string {
		recorded := fmt.Sprintf("plugin %s records version %s (scope %s)",
			target.ID, EscapeControl(entry.Version), EscapeControl(entry.Scope))
		if want == "" {
			return recorded + ", its marketplace's current version is not readable on disk"
		}
		return recorded + ", its marketplace has " + EscapeControl(want)
	}
	if run.resolveErr != nil {
		if want != "" {
			return fmt.Errorf("%s, and the real claude binary that updates it is not resolved: %w",
				why(behind[0]), run.resolveErr)
		}
		installer.skip(fmt.Sprintf("claude plugin %s in %s not updated: real claude binary not resolved: %v",
			target.ID, run.dir, run.resolveErr))
		return nil
	}
	step := installer.change
	if want == "" && installer.apply {
		// Only the read-back says whether this one changed anything.
		step = func(message string, action func() error) error {
			err := action()
			if err != nil {
				return installer.change(message, func() error { return err })
			}
			return nil
		}
	}
	// A failed command of ours names its repair; an entry pfm cannot reach already
	// does. Only ours is run with -y: an unattended install accepts no command a
	// third party's marketplace declares.
	repaired := func(message string, action func() error) error {
		if action == nil || !installer.apply || !target.Own {
			return step(message, action)
		}
		return step(message, func() error {
			if err := action(); err != nil {
				return fmt.Errorf("%w — %s", err, ClaudePluginRepair)
			}
			return nil
		})
	}
	moved, failures := installer.updateClaudePluginEntries(ctx, run, target.ID, behind, why, repaired, target.Own)
	if !installer.apply {
		return errors.Join(failures...)
	}
	after, err := claudeplugin.ReadInstalls(run.dir)
	if err != nil {
		return errors.Join(append(failures, err)...)
	}
	before, now := recordedVersions(target.ID, behind), recordedVersions(target.ID, after[target.ID])
	refreshed := false
	for _, entry := range behind {
		dir, repair := claudePluginScopeDir(target.ID, "update", entry)
		key := [2]string{entry.Scope, dir}
		if repair != "" || !moved[key] {
			continue
		}
		moved[key] = false // one line a scope
		refreshed = refreshed || now[key] != before[key]
		switch {
		case want != "" && now[key] != want:
			fix := ClaudePluginRepair
			if !target.Own {
				_, line := claudePluginUpdate(run, target.ID, entry.Scope, dir, false)
				fix = "review it in a terminal: run " + line
			}
			failures = append(failures, fmt.Errorf("%s: still at %s after claude plugin update — %s",
				why(entry), EscapeControl(now[key]), fix))
		case want == "" && now[key] != before[key]:
			_ = installer.change(fmt.Sprintf("claude plugin %s in %s (scope %s): claude plugin update moved it "+
				"from version %s to %s", target.ID, run.dir, EscapeControl(entry.Scope),
				EscapeControl(before[key]), EscapeControl(now[key])), nil)
		}
	}
	if refreshed {
		run.copiesRefreshed = append(run.copiesRefreshed, target.Name)
	}
	return errors.Join(failures...)
}
