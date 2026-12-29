package doctor

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// doctorClaudePluginBuild is the build doctor checks the plugins of:
// claude.pluginSource, home, claude.pluginCheckoutRoot, claude.plugins and the
// source clone a prior install anchored on (paths.GlobalSourceRepo, the
// marker else the default path), whose plugins/ a checkout host copies from
// when the key is unset. A clone that cannot be resolved rides as
// SourceRepoErr, named in the fallback line. claude.plugins is the effective
// list, its default when unset, so install and doctor plan one list.
func doctorClaudePluginBuild(home string, claude pfmconfig.Claude) installer.ClaudePluginBuild {
	sourceRepo, sourceRepoErr := paths.GlobalSourceRepo(home)
	return installer.ClaudePluginBuild{
		FromCheckout:  claude.PluginsFromCheckout(),
		Home:          home,
		CheckoutRoot:  claude.PluginCheckoutRoot,
		SourceRepo:    sourceRepo,
		SourceRepoErr: sourceRepoErr,
		Plugins:       claude.Plugins,
	}
}

// engineSyncHookOmission is the line printed when a set claude.plugins leaves out engine-sync: the
// plugin's hooks are the only door that rebuilds the Codex and OpenCode mirrors.
const engineSyncHookOmission = "doctor: claude.plugins omits engine-sync — no hook rebuilds the Codex and OpenCode " +
	"mirrors; add engine-sync to claude.plugins\n"

// printEngineSyncHookDoctor warns once when the effective claude.plugins names no engine-sync plugin,
// bare or as engine-sync@marketplace. An unset list is the default, which lists it, so nothing prints.
func printEngineSyncHookDoctor(stdout io.Writer, plugins []pfmconfig.ClaudePlugin, tally *doctorTally) {
	if tally.ignored.has("engine-sync") || slices.ContainsFunc(plugins, func(plugin pfmconfig.ClaudePlugin) bool {
		return plugin.Name() == "engine-sync"
	}) {
		return
	}
	tally.warn()
	fmt.Fprint(stdout, engineSyncHookOmission)
}

// printClaudePluginsDoctor checks the shared store once for the plugins build
// ensures: each {name}@professor id, from its checkout copy on a checkout host
// with checkouts and from the professor marketplace otherwise, each checkout-host
// plugin with no checkout a gap, and each id of retiredPlugins (the retired
// lists' plugin ids once ours, keyed by their successor's bare name; nil when
// the lists could not be read, a failure the caller reports) a gap while it is
// enabled, listed or configured (installer.ClaudePluginGaps), unless install
// keeps it (installer.StayingRetiredClaudePlugins, over home and dirs). A checkout host also checks
// every plugin the source clone's marketplace lists that claude.plugins does
// not, installed with no copy enabled; a marketplace list it cannot read is a
// failure. On a checkout host each gap of a plugin of ours claude.plugins
// lists is a failure, every other gap a warning, the one of a successor waiting for its submodule
// included (installer.WaitingSuccessors); a
// bare name whose source clone or checkout cannot be read is one warning
// naming the error, neither copy checked. A
// listed id pfm cannot install is one line naming it, its reason and its repair,
// in place of the "run pfm install --yes" lines that would not close it, even
// on a store never set up; with the plugin records unreadable, each id that
// needs a known marketplace and is not proven enabled and installed is named as
// one pfm cannot check. A bare name of ours that is not enabled or not installed
// is told the repository it installs from and that a failing install means the
// entry is wrong. A plugin enabled under two or more keys, and a
// marketplace pfm install adds that is registered from another source, are one
// warning each with its repair. An unreadable marketplace record is a failure
// for the ids that need it; every other listed plugin is still checked. An
// enabled Go binary plugin checkout copy whose matching executable is gone
// is a gap (installer.GoPluginBinaryGap).
func printClaudePluginsDoctor(
	stdout io.Writer,
	store string,
	env paths.Env,
	build installer.ClaudePluginBuild,
	retiredPlugins map[string][]string,
	tally *doctorTally,
	dirs ...string,
) {
	build, listErr := build.WithMarketplacePlugins()
	if listErr != nil {
		tally.failures += printRow(
			stdout,
			"doctor: claude_plugins %v — repair it, then run pfm install --yes\n",
			listErr,
		)
	}
	targets := tally.ignored.targets(installer.ClaudePluginTargets(build))
	// An id install keeps gets no row telling the user to remove it.
	kept := installer.StayingRetiredClaudePlugins(build.Home, dirs, retiredPlugins, build)
	retiredPlugins = installer.WithoutKeptRetired(retiredPlugins, kept)
	targets, waiting := installer.WaitingSuccessors(targets, kept)
	failing := listedPluginGaps(build.FromCheckout, targets)
	var cannotInstall []installer.ClaudePluginGap
	for index := range waiting {
		cannotInstall = append(cannotInstall, installer.ClaudePluginFallbackGap(waiting[index]))
	}
	for index := range targets {
		if targets[index].Fallback != "" {
			cannotInstall = append(cannotInstall, installer.ClaudePluginFallbackGap(targets[index]))
		}
	}
	unresolved, recordErr := installer.ClaudePluginsUnresolved(store, targets)
	if recordErr != nil {
		tally.failures += printRow(
			stdout,
			"doctor: claude_plugins could not read the plugin records in %s: %v\n",
			store,
			recordErr,
		)
	}
	resolved := make([]installer.ClaudePluginTarget, 0, len(targets))
	for index := range targets {
		target := &targets[index]
		if target.Undecided != "" {
			// The build cannot tell which copy it ensures, so neither is checked.
			cannotInstall = append(cannotInstall, installer.ClaudePluginGap{
				Problem: "plugin " + target.Name + " cannot be checked: " + target.UndecidedNote(),
				Fix:     undecidedCopyFix,
			})
			continue
		}
		if gap, ok := unresolved[target.ID]; ok {
			cannotInstall = append(cannotInstall, installer.ClaudePluginGap{
				Problem: "plugin " + target.ID + " cannot be installed: " + gap.Problem, Fix: gap.Fix,
			})
			continue
		}
		if recordErr != nil && target.NeedsKnownMarketplace() {
			// The unreadable records hide whether its marketplace is known; the id itself comes from config.
			if !enabledAndInstalled(store, *target, retiredPlugins) {
				cannotInstall = append(cannotInstall, installer.ClaudePluginGap{
					Problem: "plugin " + target.ID + " cannot be checked: marketplace " + target.MarketplaceName +
						" cannot be looked up while the plugin records are unreadable, and its " +
						pfmconfig.KeyClaudePlugins + " entry has no source",
					Fix: unreadableRecordsFix,
				})
			}
			continue
		}
		resolved = append(resolved, *target)
	}
	targets = resolved
	path := filepath.Join(store, "settings.json")
	gaps, err := installer.ClaudePluginGaps(path, targets, retiredPlugins)
	if errors.Is(err, installer.ErrClaudeSettingsAbsent) {
		fmt.Fprintf(stdout, "doctor: claude_plugins skipped: %v (store never set up)\n", err)
		printClaudePluginGaps(stdout, cannotInstall, tally, failing)
		return
	}
	if err != nil {
		tally.fail()
		printClaudePluginGaps(stdout, cannotInstall, tally, failing)
		fmt.Fprintf(stdout, "doctor: claude_plugins could not read %s: %v\n", path, err)
		return
	}
	missing, err := installer.ClaudePluginsNotInstalled(store, targets)
	if err != nil {
		tally.fail()
		printClaudePluginGaps(stdout, cannotInstall, tally, failing)
		fmt.Fprintf(
			stdout,
			"doctor: claude_plugins could not read %s: %v\n",
			filepath.Join(store, "plugins", "installed_plugins.json"),
			err,
		)
		return
	}
	for _, id := range missing {
		gaps = append(gaps, installer.ClaudePluginGap{
			Problem: "plugin " + id + " not installed in " + store, Fix: installer.ClaudePluginRepair,
		})
	}
	// Claude records each installed checkout copy's version, which a refreshed copy does not move;
	// a target not installed is named above, its install the one repair.
	installedTargets := slices.DeleteFunc(slices.Clone(targets), func(target installer.ClaudePluginTarget) bool {
		return slices.Contains(missing, target.ID)
	})
	cacheGaps, cacheErr := installer.ClaudePluginCacheGaps(store, installedTargets)
	if cacheErr != nil {
		tally.failures += printRow(stdout, "doctor: claude_plugins could not read the plugin cache: %v\n", cacheErr)
	}
	gaps = append(gaps, cacheGaps...)
	gaps = bareNameInstallFixes(gaps, targets, store)
	marketplaceGaps, marketplaceErr := installer.ClaudePluginMarketplaceGaps(store, targets)
	// An unreadable known_marketplaces.json is one failure, reported once: by recordErr, else here.
	knownMarketplaces := filepath.Join(store, "plugins", "known_marketplaces.json")
	if marketplaceErr != nil && (recordErr == nil || !strings.Contains(recordErr.Error(), knownMarketplaces)) {
		tally.failures += printRow(
			stdout,
			"doctor: claude_plugins could not read %s: %v\n",
			knownMarketplaces,
			marketplaceErr,
		)
	}
	gaps = append(gaps, marketplaceGaps...)
	for index := range targets {
		if gap, found := installer.GoPluginBinaryGap(env, build.Home, targets[index]); found {
			gaps = append(gaps, gap)
		}
	}
	gaps = tally.ignored.gaps(append(gaps, cannotInstall...))
	if len(gaps) == 0 && listErr == nil && recordErr == nil && marketplaceErr == nil && cacheErr == nil {
		fmt.Fprintln(stdout, "doctor: claude_plugins ok")
		return
	}
	printClaudePluginGaps(stdout, gaps, tally, failing)
}

// undecidedCopyFix is the repair of a bare name whose source clone or checkout could not be read.
const undecidedCopyFix = "repair the path named, or run pfm install --yes from inside your Professor clone to record it again"

// unreadableRecordsFix is the repair of an id doctor could not check for want of a readable record.
const unreadableRecordsFix = "repair the unreadable file named above, then run pfm doctor again"

// enabledAndInstalled reports whether target is proven enabled in the store's settings.json and
// installed in its plugins/installed_plugins.json, which needs no marketplace lookup. A record
// that cannot be read proves nothing.
func enabledAndInstalled(
	store string,
	target installer.ClaudePluginTarget,
	retiredPlugins map[string][]string,
) bool {
	one := []installer.ClaudePluginTarget{target}
	gaps, err := installer.ClaudePluginGaps(filepath.Join(store, "settings.json"), one, retiredPlugins)
	if err != nil || len(gaps) != 0 {
		return false
	}
	missing, err := installer.ClaudePluginsNotInstalled(store, one)
	return err == nil && len(missing) == 0
}

// bareNameInstallFix is the repair for a bare plugin name of ours that is not enabled or not
// installed. pfm cannot know offline whether the repository exists, so after the generic repair
// the line names the source pfm install uses and says what a failing install means: a typo
// installs from nothing, and "run pfm install --yes" alone would never close it.
func bareNameInstallFix(target installer.ClaudePluginTarget) string {
	return installer.ClaudePluginRepair + "; if it keeps failing, " + installer.BareClaudePluginRepair(target.Name)
}

// bareNameInstallFixes swaps the generic repair of every "not enabled" and "not installed" gap of
// a bare name that installs from GitHub for bareNameInstallFix. A local checkout copy has a
// checkout to name instead and keeps its repair. A "not enabled" one whose install record in store
// remains names the version it holds: the marketplace's current version is Claude Code's alone to
// read, and pfm install brings that record to it before enabling it.
func bareNameInstallFixes(
	gaps []installer.ClaudePluginGap,
	targets []installer.ClaudePluginTarget,
	store string,
) []installer.ClaudePluginGap {
	for index := range gaps {
		if gaps[index].Fix != installer.ClaudePluginRepair {
			continue
		}
		for position := range targets {
			target := &targets[position]
			if !target.Own || target.Local || !strings.HasPrefix(gaps[index].Problem, "plugin "+target.ID+" not ") {
				continue
			}
			gaps[index].Fix = bareNameInstallFix(*target)
			if strings.HasPrefix(gaps[index].Problem, "plugin "+target.ID+" not enabled ") {
				versions, err := installer.ClaudePluginRecordedVersions(store, target.ID)
				switch {
				case err != nil:
					gaps[index].Problem += " (its install record unreadable: " + err.Error() + ")"
				case len(versions) != 0:
					gaps[index].Problem += " (its install record holds version " + strings.Join(versions, ", ") +
						", which may be behind its marketplace)"
				}
			}
			break
		}
	}
	return gaps
}

// listedPluginGaps is the gaps a checkout host fails on: each naming a plugin
// of ours claude.plugins lists, which must run from its checkout copy, enabled. On
// claude.pluginSource release no gap fails.
func listedPluginGaps(fromCheckout bool, targets []installer.ClaudePluginTarget) func(installer.ClaudePluginGap) bool {
	var listed []string
	if fromCheckout {
		for index := range targets {
			if targets[index].Own && !targets[index].InstallOnly {
				listed = append(listed, targets[index].Name)
			}
		}
	}
	return func(gap installer.ClaudePluginGap) bool {
		return slices.ContainsFunc(
			listed,
			func(name string) bool { return installer.ClaudePluginGapNames(gap.Problem, name) },
		)
	}
}

// printClaudePluginGaps prints one line per gap, its problem and its repair:
// a failure, marked FAIL, where failing says so, else a warning.
func printClaudePluginGaps(
	stdout io.Writer,
	gaps []installer.ClaudePluginGap,
	tally *doctorTally,
	failing func(installer.ClaudePluginGap) bool,
) {
	for _, gap := range tally.ignored.gaps(gaps) {
		mark := ""
		if failing(gap) {
			tally.fail()
			mark = "FAIL "
		} else {
			tally.warn()
		}
		fmt.Fprintf(stdout, "doctor: claude_plugins %s%s — %s\n", mark, gap.Problem, gap.Fix)
	}
}

// firstVisit reports whether path's physical location is new to seen, and
// marks it seen.
func firstVisit(seen map[string]bool, path string) bool {
	physical := paths.PhysicalPath(path)
	if seen[physical] {
		return false
	}
	seen[physical] = true
	return true
}
