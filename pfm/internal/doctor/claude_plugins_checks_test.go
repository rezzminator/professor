package doctor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

var doctorPluginNames = []string{
	"cache-live-control", "handoff-compaction", "thinking-harder", "god-speed",
	"engine-sync", "flights", "crosschat", "professor",
}

var doctorPluginIDs = func() []string {
	ids := make([]string, 0, len(doctorPluginNames))
	for _, name := range doctorPluginNames {
		ids = append(ids, name+"@professor")
	}
	return ids
}()

var releaseTargets = installer.ClaudePluginTargets(
	installer.ClaudePluginBuild{Plugins: pfmconfig.DefaultClaudePlugins()},
)

var pluginManifest = filepath.Join(".claude-plugin", "plugin.json")

// bareNameFix is what doctor tells for a bare plugin name of ours that is not enabled or not
// installed: the repair, the source it installs from and what a persistent failure means.
func bareNameFix(name string) string {
	return "run pfm install --yes; if it keeps failing, " + installer.BareClaudePluginRepair(name)
}

// writeDoctorCache records id at version in dir's plugins/installed_plugins.json,
// which writeDoctorInstalledPlugins wrote, its installPath holding files: the
// snapshot Claude records for it.
func writeDoctorCache(t *testing.T, dir, id, version string, files map[string]string) {
	t.Helper()
	path := filepath.Join(dir, "plugins", "installed_plugins.json")
	var record struct {
		Version int                         `json:"version"`
		Plugins map[string][]map[string]any `json:"plugins"`
	}
	must(t, json.Unmarshal(mustValue(os.ReadFile(path))(t), &record))
	for _, entry := range record.Plugins[id] {
		entry["version"] = version
		installPath, _ := entry["installPath"].(string)
		for rel, content := range files {
			writeFile(t, filepath.Join(installPath, rel), content)
		}
	}
	writeJSON(t, path, record)
}

// writeDoctorInstalledPlugins records ids in dir's plugins/installed_plugins.json
// the way claude does, each a user entry with an installPath that exists.
func writeDoctorInstalledPlugins(t *testing.T, dir string, ids ...string) {
	t.Helper()
	plugins := map[string]any{}
	for _, id := range ids {
		installPath := filepath.Join(dir, "plugins", "cache", id)
		mkdir(t, installPath)
		plugins[id] = []any{map[string]any{"scope": "user", "installPath": installPath}}
	}
	writeJSON(t, filepath.Join(dir, "plugins", "installed_plugins.json"),
		map[string]any{"version": 2, "plugins": plugins})
}

func writeEnabledPlugins(t *testing.T, path string, enabled map[string]bool) {
	t.Helper()
	writeJSON(t, path, map[string]any{"enabledPlugins": enabled})
}

// checkPlugins runs the claude_plugins section over store and compares its
// whole output and tally.
func checkPlugins(
	t *testing.T, store string, build installer.ClaudePluginBuild, retired map[string][]string,
	want string, warnings, failures int,
) {
	t.Helper()
	var out bytes.Buffer
	tally := &doctorTally{}
	printClaudePluginsDoctor(&out, store, &paths.MapEnv{}, build, retired, tally)
	wantDoctor(t, out.String(), tally, want, warnings, failures)
}

// cannotInstall is the row naming a listed third-party plugin that pfm install cannot install.
func cannotInstall(id, marketplace string) string {
	return "doctor: claude_plugins plugin " + id + " cannot be installed: marketplace " + marketplace +
		" is not known to Claude Code and its claude.plugins entry has no source — " +
		installer.ClaudePluginUnresolvedFix + "\n"
}

// cannotCheck is the row naming a listed plugin whose marketplace cannot be looked up.
func cannotCheck(id, marketplace string) string {
	return "doctor: claude_plugins plugin " + id + " cannot be checked: marketplace " + marketplace +
		" cannot be looked up while the plugin records are unreadable, and its claude.plugins entry has no source — " +
		"repair the unreadable file named above, then run pfm doctor again\n"
}

// TestClaudePluginsDoctorNamesAPluginItCannotInstall: a listed third-party id whose marketplace
// Claude Code does not know and whose entry has no source is one warning naming it, the reason
// and the repair, in place of the generic "run pfm install --yes" lines that would not help, even
// beside the skipped row of a store with no settings.json; with a source it is the generic lines;
// an id installed and enabled needs no marketplace; and an unreadable marketplace record is a
// failure for the ids that need it while every other listed plugin is still checked.
func TestClaudePluginsDoctorNamesAPluginItCannotInstall(t *testing.T) {
	typesafe := pfmconfig.ClaudePlugin{ID: "typesafe@typesafe-ai"}
	sourced := pfmconfig.ClaudePlugin{ID: "typesafe@typesafe-ai", Source: "typesafe-ai/skills"}
	gone := pfmconfig.ClaudePlugin{ID: "installed@gone-market"}
	const otherMarket = `{"some-other":{}}`
	gaps := func(path, store string) string {
		return "doctor: claude_plugins plugin typesafe@typesafe-ai not enabled in " + path + " — run pfm install --yes\n" +
			"doctor: claude_plugins plugin typesafe@typesafe-ai not installed in " + store + " — run pfm install --yes\n"
	}
	unreadable := func(store, err string) string {
		return "doctor: claude_plugins could not read the plugin records in " + store + ": parse " +
			filepath.Join(store, "plugins", "known_marketplaces.json") + ": " + err + "\n"
	}
	cannot := cannotInstall("typesafe@typesafe-ai", "typesafe-ai")
	for _, test := range []struct {
		name               string
		plugins            []pfmconfig.ClaudePlugin
		noSettings         bool
		known              string
		want               func(path, store string) string
		warnings, failures int
		ignored            ignoredPlugins
	}{
		{
			name: "no source", plugins: []pfmconfig.ClaudePlugin{typesafe, gone}, known: otherMarket,
			want: func(string, string) string { return cannot }, warnings: 1,
		},
		{
			name: "no source, the plugin ignored", plugins: []pfmconfig.ClaudePlugin{typesafe, gone}, known: otherMarket,
			want:    func(string, string) string { return "doctor: claude_plugins ok\n" },
			ignored: ignoredPlugins{"typesafe"},
		},
		{
			name: "no source and no settings.json", plugins: []pfmconfig.ClaudePlugin{typesafe, gone},
			noSettings: true, known: otherMarket,
			want: func(path, _ string) string {
				// Nothing is enabled in a store never set up: the installed id needs its marketplace too.
				return "doctor: claude_plugins skipped: no settings.json at " + path + " (store never set up)\n" +
					cannot + cannotInstall("installed@gone-market", "gone-market")
			},
			warnings: 2,
		},
		{
			name: "with a source", plugins: []pfmconfig.ClaudePlugin{sourced, gone}, known: otherMarket,
			want: gaps, warnings: 2,
		},
		{
			name:    "an unreadable marketplace record",
			plugins: []pfmconfig.ClaudePlugin{{ID: "thinking-harder"}, gone, typesafe}, known: `{`,
			want: func(path, store string) string {
				return unreadable(store, "unexpected end of JSON input") +
					"doctor: claude_plugins plugin thinking-harder@professor not enabled in " + path + " — " +
					bareNameFix("thinking-harder") + "\n" +
					"doctor: claude_plugins plugin thinking-harder@professor not installed in " + store + " — " +
					bareNameFix("thinking-harder") + "\n" +
					cannotCheck("typesafe@typesafe-ai", "typesafe-ai")
			},
			warnings: 3, failures: 1,
		},
		{
			name: "a marketplace record of the wrong type", plugins: []pfmconfig.ClaudePlugin{sourced, gone}, known: `[]`,
			want: func(path, store string) string {
				// The one unreadable file behind both reads is one failure.
				wrongType := json.Unmarshal([]byte(`[]`), &map[string]json.RawMessage{})
				return unreadable(store, wrongType.Error()) + gaps(path, store)
			},
			warnings: 2, failures: 1,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := t.TempDir()
			path := filepath.Join(store, "settings.json")
			if !test.noSettings {
				writeEnabledPlugins(t, path, map[string]bool{"installed@gone-market": true})
			}
			writeDoctorInstalledPlugins(t, store, "installed@gone-market")
			writeFile(t, filepath.Join(store, "plugins", "known_marketplaces.json"), test.known)
			var out bytes.Buffer
			tally := &doctorTally{ignored: test.ignored}
			build := installer.ClaudePluginBuild{Plugins: test.plugins}
			printClaudePluginsDoctor(&out, store, &paths.MapEnv{}, build, nil, tally)
			wantDoctor(t, out.String(), tally, test.want(path, store), test.warnings, test.failures)
		})
	}
}

func TestClaudePluginsDoctorStore(t *testing.T) {
	first, second := doctorPluginIDs[0], doctorPluginIDs[1]
	type fixture struct {
		store, path, record, marketplaces string
		enabled                           map[string]bool
	}
	// secondOff is the one row a gap of the second plugin prints.
	secondOff := func(where string) string {
		return "doctor: claude_plugins plugin " + second + " " + where + " — " + bareNameFix(
			"handoff-compaction",
		) + "\n"
	}
	twice := func(name, keys, path string) string {
		return "doctor: claude_plugins plugin " + name + " enabled twice (" + keys + ") in " + path +
			" — keep one copy: claude plugin disable each other key\n"
	}
	couldNot := func(path string, err error) string {
		return fmt.Sprintf("doctor: claude_plugins could not read %s: %v\n", path, err)
	}
	for _, test := range []struct {
		name               string
		arrange            func(t *testing.T, f fixture)
		want               func(f fixture) string
		warnings, failures int
	}{
		{name: "clean", want: func(fixture) string { return "doctor: claude_plugins ok\n" }},
		{
			name:     "disabled",
			arrange:  func(_ *testing.T, f fixture) { f.enabled[second] = false },
			want:     func(f fixture) string { return secondOff("not enabled in " + f.path) },
			warnings: 1,
		},
		{
			name: "disabled at an old version",
			arrange: func(t *testing.T, f fixture) {
				f.enabled[second] = false
				writeDoctorCache(t, f.store, second, "0.9.0", nil)
			},
			want: func(f fixture) string {
				return secondOff("not enabled in " + f.path +
					" (its install record holds version 0.9.0, which may be behind its marketplace)")
			},
			warnings: 1,
		},
		{
			name: "uninstalled",
			arrange: func(t *testing.T, f fixture) {
				writeDoctorInstalledPlugins(t, f.store, slices.Delete(slices.Clone(doctorPluginIDs), 1, 2)...)
			},
			want:     func(f fixture) string { return secondOff("not installed in " + f.store) },
			warnings: 1,
		},
		{
			name: "absent",
			arrange: func(_ *testing.T, f fixture) {
				clear(f.enabled)
			},
			want: func(f fixture) string {
				_, err := installer.ClaudePluginGaps(f.path, releaseTargets, nil)
				return fmt.Sprintf("doctor: claude_plugins skipped: %v (store never set up)\n", err)
			},
		},
		{
			name:    "settings unreadable",
			arrange: func(t *testing.T, f fixture) { mkdir(t, f.path) },
			want: func(f fixture) string {
				_, err := installer.ClaudePluginGaps(f.path, releaseTargets, nil)
				return couldNot(f.path, err)
			},
			failures: 1,
		},
		{
			name:    "record unreadable",
			arrange: func(t *testing.T, f fixture) { writeFile(t, f.record, "{") },
			want: func(f fixture) string {
				_, err := installer.ClaudePluginsNotInstalled(f.store, releaseTargets)
				return couldNot(f.record, err)
			},
			failures: 1,
		},
		{
			name: "unmanaged duplicate",
			arrange: func(_ *testing.T, f fixture) {
				f.enabled["tinsel@professor"], f.enabled["tinsel@elsewhere"] = true, true
				f.enabled["callmeter@professor"], f.enabled["solo@one"], f.enabled["solo@two"] = true, true, false
			},
			want:     func(f fixture) string { return twice("tinsel", "tinsel@elsewhere and tinsel@professor", f.path) },
			warnings: 1,
		},
		{
			name:    "managed plus a stranger",
			arrange: func(_ *testing.T, f fixture) { f.enabled["cache-live-control@elsewhere"] = true },
			want: func(f fixture) string {
				return twice("cache-live-control", "cache-live-control@elsewhere and "+first, f.path)
			},
			warnings: 1,
		},
		{
			name: "foreign marketplace",
			arrange: func(t *testing.T, f fixture) {
				foreign := func(repo string) map[string]any {
					return map[string]any{"source": map[string]any{"source": "github", "repo": repo}}
				}
				writeJSON(t, f.marketplaces, map[string]any{
					"professor": foreign("someone-else/professor"),
					"callmeter": foreign("someone-else/callmeter"),
				})
			},
			// One marketplace serves every plugin of ours, so each is named; pfm install re-points it.
			want: func(f fixture) string {
				rows := ""
				for _, id := range doctorPluginIDs {
					rows += "doctor: claude_plugins plugin " + id + " marketplace professor in " + f.marketplaces +
						" points at someone-else/professor, want rezzminator/professor — run pfm install --yes\n"
				}
				return rows
			},
			warnings: len(doctorPluginIDs),
		},
		{
			name:    "marketplaces unreadable",
			arrange: func(t *testing.T, f fixture) { writeFile(t, f.marketplaces, "{") },
			want: func(f fixture) string {
				_, err := installer.ClaudePluginMarketplaceGaps(f.store, releaseTargets)
				return couldNot(f.marketplaces, err)
			},
			failures: 1,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := t.TempDir()
			f := fixture{
				store: store, path: filepath.Join(store, "settings.json"), enabled: map[string]bool{},
				record:       filepath.Join(store, "plugins", "installed_plugins.json"),
				marketplaces: filepath.Join(store, "plugins", "known_marketplaces.json"),
			}
			for _, id := range doctorPluginIDs {
				f.enabled[id] = true
			}
			writeDoctorInstalledPlugins(t, store, doctorPluginIDs...)
			if test.arrange != nil {
				test.arrange(t, f)
			}
			// "absent" clears the map and writes no file; "settings unreadable" made a directory.
			if _, err := os.Stat(f.path); err != nil && len(f.enabled) > 0 {
				writeEnabledPlugins(t, f.path, f.enabled)
			}
			build := installer.ClaudePluginBuild{Plugins: pfmconfig.DefaultClaudePlugins()}
			checkPlugins(t, store, build, nil, test.want(f), test.warnings, test.failures)
		})
	}
}

// TestClaudePluginsDoctorBareNameNamesItsSource: a bare claude.plugins name that is not enabled or
// not installed is told where pfm install gets it from and that a failing install means the entry
// is wrong, not only "run pfm install --yes" (a typo installs from no repository, so that repair
// can never close the gap). A checkout host with no checkout of it says the same, then why it
// installs nothing.
func TestClaudePluginsDoctorBareNameNamesItsSource(t *testing.T) {
	// With claude.pluginSource checkout a listed plugin off its checkout copy fails: each line is marked FAIL.
	for _, test := range []struct {
		name               string
		checkout           bool
		mark, note         string
		warnings, failures int
	}{
		{name: "release", warnings: 2},
		{
			name: "checkout source without a checkout", checkout: true, mark: "FAIL ",
			note: "doctor: claude_plugins FAIL plugin agent-efort is not installed with claude.pluginSource checkout: " +
				"claude.pluginCheckoutRoot unset and no source clone — " +
				"check the plugin out where named, or set claude.pluginCheckoutRoot, then run pfm install --yes\n",
			failures: 3,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := t.TempDir()
			path := filepath.Join(store, "settings.json")
			writeEnabledPlugins(t, path, map[string]bool{})
			mkdir(t, filepath.Join(store, "plugins"))
			build := installer.ClaudePluginBuild{
				FromCheckout: test.checkout, Home: t.TempDir(), Plugins: []pfmconfig.ClaudePlugin{{ID: "agent-efort"}},
			}
			row := "doctor: claude_plugins " + test.mark + "plugin agent-efort@professor not "
			want := row + "enabled in " + path + " — " + bareNameFix("agent-efort") + "\n" +
				row + "installed in " + store + " — " + bareNameFix("agent-efort") + "\n" + test.note
			checkPlugins(t, store, build, nil, want, test.warnings, test.failures)
		})
	}
}

// TestClaudePluginsDoctorNamesIdsWhilePluginRecordsAreUnreadable: the ids a listed entry needs a
// known marketplace for come from claude.plugins, not from the unreadable records, so doctor names
// each one it cannot verify beside the failure naming the file: a settings.json that is unreadable
// as well, and the one id the readable records show enabled and installed, change nothing about
// that; an id with a source needs no known marketplace and is never named here.
func TestClaudePluginsDoctorNamesIdsWhilePluginRecordsAreUnreadable(t *testing.T) {
	first := cannotCheck("first@one-market", "one-market")
	fine := cannotCheck("fine@fine-market", "fine-market")
	last := cannotCheck("last@three-market", "three-market")
	build := installer.ClaudePluginBuild{Plugins: []pfmconfig.ClaudePlugin{
		{ID: "first@one-market"},
		{ID: "fine@fine-market"},
		{ID: "sourced@two-market", Source: "o/two"},
		{ID: "last@three-market"},
	}}
	for _, settingsUnreadable := range []bool{false, true} {
		name := map[bool]string{false: "known_marketplaces.json unreadable", true: "settings.json unreadable"}
		t.Run(name[settingsUnreadable], func(t *testing.T) {
			store := t.TempDir()
			path := filepath.Join(store, "settings.json")
			writeEnabledPlugins(t, path, map[string]bool{"fine@fine-market": true})
			writeDoctorInstalledPlugins(t, store, "fine@fine-market")
			writeFile(t, filepath.Join(store, "plugins", "known_marketplaces.json"), "{")
			if settingsUnreadable {
				replaceWithDirectory(t, path)
			}
			_, recordErr := installer.ClaudePluginsUnresolved(store, installer.ClaudePluginTargets(build))
			want := "doctor: claude_plugins could not read the plugin records in " + store + ": " + recordErr.Error() + "\n"
			if settingsUnreadable {
				_, err := installer.ClaudePluginGaps(path, nil, nil)
				want += first + fine + last + "doctor: claude_plugins could not read " + path + ": " + err.Error() + "\n"
				checkPlugins(t, store, build, nil, want, 3, 2)
				return
			}
			row := "doctor: claude_plugins plugin sourced@two-market not "
			want += row + "enabled in " + path + " — run pfm install --yes\n" +
				row + "installed in " + store + " — run pfm install --yes\n" + first + last
			checkPlugins(t, store, build, nil, want, 4, 1)
		})
	}
}

func TestClaudePluginsDoctorDedupesMissingTailThroughSymlinkedParent(t *testing.T) {
	root := t.TempDir()
	physical := filepath.Join(root, "physical")
	mkdir(t, physical)
	alias := filepath.Join(root, "alias")
	must(t, os.Symlink(physical, alias))
	seen := map[string]bool{}
	if !firstVisit(seen, filepath.Join(alias, "settings.json")) ||
		firstVisit(seen, filepath.Join(physical, "settings.json")) || len(seen) != 1 {
		t.Fatalf("missing settings target visited more than once: %v", seen)
	}
}

// cloneWithUninitialised is a source clone under home whose plugins/ is root,
// whose marketplace lists names, and which registers the submodule plugins/{waiting},
// its checkout taken out of root.
func cloneWithUninitialised(t *testing.T, home, root string, names []string, waiting string) string {
	t.Helper()
	clone := filepath.Join(home, "clone")
	must(t, os.RemoveAll(filepath.Join(root, waiting)))
	writeMarketplace(t, clone, names)
	writeFile(t, filepath.Join(clone, ".gitmodules"), "path = plugins/"+waiting+"\n")
	must(t, os.Symlink(root, filepath.Join(clone, "plugins")))
	return clone
}

// writeMarketplace writes clone's professor marketplace listing names.
func writeMarketplace(t *testing.T, clone string, names []string) {
	t.Helper()
	entries := []any{}
	for _, name := range names {
		entries = append(entries, map[string]any{"name": name, "source": "./plugins/" + name})
	}
	writeJSON(t, filepath.Join(clone, ".claude-plugin", "marketplace.json"),
		map[string]any{"name": "professor", "plugins": entries})
}

// checkoutHost is a checkout host whose every plugin is enabled, installed and copied.
type checkoutHost struct {
	t                       *testing.T
	home, store, root, path string
	build                   installer.ClaudePluginBuild
	enabled                 map[string]bool
}

func (h *checkoutHost) mirror(name string) string {
	return filepath.Join(h.home, ".local", "share", "professor-dev", "plugins", name)
}

func (h *checkoutHost) checkout(name string) string {
	return filepath.Join(h.root, name, "plugins", name)
}

// writeManifests writes content as the plugin.json of name's checkout and copy.
func (h *checkoutHost) writeManifests(name, content string) {
	h.t.Helper()
	for _, directory := range []string{h.checkout(name), h.mirror(name)} {
		writeFile(h.t, filepath.Join(directory, pluginManifest), content)
	}
}

// install records ids installed at 1.0.0, Claude's snapshot holding the checkout's content;
// only a local copy's snapshot is checked.
func (h *checkoutHost) install(ids []string) {
	h.t.Helper()
	writeDoctorInstalledPlugins(h.t, h.store, ids...)
	for _, id := range ids {
		writeDoctorCache(h.t, h.store, id, "1.0.0", map[string]string{pluginManifest: `{"version":"1.0.0"}`})
	}
}

func (h *checkoutHost) fail(where string) string {
	return "doctor: claude_plugins FAIL plugin " + doctorPluginIDs[0] + " " + where + "\n"
}

// TestClaudePluginsDoctorChecksTheBuildsCopies: claude.pluginSource checkout
// with its checkouts checks the {name}@professor ids and their copies — each gap of a
// listed plugin a FAIL — a plugin with no checkout names its reason and fails,
// an enabled id of the retired lists is named with its successor, and a
// marketplace plugin claude.plugins does not list is checked
// installed with no copy enabled, a warning when enabled.
func TestClaudePluginsDoctorChecksTheBuildsCopies(t *testing.T) {
	names, lead := doctorPluginNames, doctorPluginNames[0]
	// retiredID is the retired lists' claudePlugins, its one id enabled in the retired states.
	const retiredID = "old-cache@old-cache"
	record := func(h *checkoutHost) string { return filepath.Join(h.store, "plugins", "installed_plugins.json") }
	// fromClone is the build of a host whose claude.pluginCheckoutRoot is root, "" for unset.
	fromClone := func(home, root string) installer.ClaudePluginBuild {
		return doctorClaudePluginBuild(home, pfmconfig.Claude{
			PluginCheckoutRoot: root,
			PluginSource:       pfmconfig.PluginSourceCheckout,
			Plugins:            pfmconfig.DefaultClaudePlugins(),
		})
	}
	// marketplace points the build at a source clone listing listed.
	marketplace := func(listed []string) func(h *checkoutHost) {
		return func(h *checkoutHost) {
			h.build.SourceRepo = filepath.Join(h.home, "clone")
			writeMarketplace(h.t, h.build.SourceRepo, listed)
		}
	}
	// unlisted: the source clone's marketplace lists callmeter, which claude.plugins does not.
	unlisted := func(enabled bool) func(h *checkoutHost) {
		return func(h *checkoutHost) {
			marketplace(append(slices.Clone(names), "callmeter"))(h)
			h.enabled["callmeter@professor"] = enabled
			h.install(append(slices.Clone(doctorPluginIDs), "callmeter@professor"))
		}
	}
	behind := func(h *checkoutHost) {
		// The checkout moved to 2.0.0; Claude still records its 1.0.0 snapshot.
		h.writeManifests(lead, `{"version":"2.0.0"}`)
		writeDoctorCache(h.t, h.store, doctorPluginIDs[0], "1.0.0",
			map[string]string{pluginManifest: `{"version":"2.0.0"}`})
	}
	for _, test := range []struct {
		name string
		// build replaces the default build before the checkouts exist; arrange breaks the clean host.
		build              func(h *checkoutHost)
		arrange            func(h *checkoutHost)
		want               func(h *checkoutHost) string // nil: ok
		warnings, failures int
	}{
		{name: "checkout clean"},
		{
			name:    "checkout retired copy enabled",
			arrange: func(h *checkoutHost) { h.enabled[retiredID] = true },
			want: func(h *checkoutHost) string {
				return "doctor: claude_plugins plugin " + retiredID + " retired (now " + lead + ") but still enabled in " +
					h.path + " — claude plugin uninstall " + retiredID +
					" --scope user; if claude.plugins still lists it, replace that entry with " + lead + "\n"
			},
			warnings: 1,
		},
		{
			name: "checkout copy symlinked",
			arrange: func(h *checkoutHost) {
				must(h.t, os.RemoveAll(h.mirror(lead)))
				must(h.t, os.Symlink(h.checkout(lead), h.mirror(lead)))
			},
			want: func(h *checkoutHost) string {
				return h.fail("copy " + h.mirror(lead) +
					" is a symlink: Claude refuses plugin files outside its marketplace — run pfm install --yes")
			},
			failures: 1,
		},
		{
			name:    "checkout copy missing",
			arrange: func(h *checkoutHost) { must(h.t, os.RemoveAll(h.mirror(lead))) },
			want: func(h *checkoutHost) string {
				return h.fail("copy " + h.mirror(lead) + " missing — run pfm install --yes")
			},
			failures: 1,
		},
		{
			name: "checkout copy differs",
			arrange: func(h *checkoutHost) {
				writeFile(h.t, filepath.Join(h.mirror(lead), pluginManifest), `{"old":1}`)
			},
			want: func(h *checkoutHost) string {
				return h.fail("copy " + h.mirror(lead) + " differs from " + h.checkout(lead) + " — run pfm install --yes")
			},
			failures: 1,
		},
		{
			// No marker, no key and no clone at the default path: the checkouts under src/ are not looked at.
			name:  "checkout fallback",
			build: func(h *checkoutHost) { h.build = fromClone(h.home, "") },
			want: func(h *checkoutHost) string {
				rows := ""
				for _, name := range names {
					manifest := filepath.Join(h.home, ".professor", "plugins", name, "plugins", name, pluginManifest)
					rows += "doctor: claude_plugins FAIL plugin " + name +
						" is not installed with claude.pluginSource checkout: no checkout at " + manifest +
						" (the source clone's plugins/; claude.pluginCheckoutRoot unset) — " +
						"check the plugin out where named, or set claude.pluginCheckoutRoot, then run pfm install --yes\n"
				}
				return rows
			},
			failures: len(names),
		},
		{
			// No marker and no key: the clone at the default path holds the checkouts.
			name: "checkout from the default source clone",
			build: func(h *checkoutHost) {
				h.root = filepath.Join(h.home, ".professor", "plugins")
				h.build = fromClone(h.home, "")
			},
		},
		{
			// The copies a prior install enabled stay; the clone it recorded is gone.
			name: "checkout source clone moved away",
			build: func(h *checkoutHost) {
				clone := filepath.Join(h.home, "moved")
				mkdir(h.t, clone)
				must(h.t, paths.WriteSourceRepoMarker(h.home, clone))
				must(h.t, os.RemoveAll(clone))
				h.build = fromClone(h.home, "")
				if h.build.SourceRepoErr == nil {
					h.t.Fatalf("build = %+v, want the moved clone's resolve error", h.build)
				}
			},
			want: func(h *checkoutHost) string {
				reason := h.build.SourceRepoErr.Error()
				rows := "doctor: claude_plugins marketplace plugin list unread: source clone unresolved: " +
					reason + " — repair it, then run pfm install --yes\n"
				for _, name := range names {
					rows += "doctor: claude_plugins FAIL plugin " + name + " cannot be checked: its checkout is undecided: " +
						"source clone unresolved (claude.pluginCheckoutRoot unset): " + reason +
						" — repair the path named, or run pfm install --yes from inside your Professor clone to record it again\n"
				}
				return rows
			},
			failures: len(names) + 1,
		},
		{name: "checkout unlisted plugin disabled", arrange: unlisted(false)},
		{
			name:    "checkout unlisted plugin enabled",
			arrange: unlisted(true),
			want: func(h *checkoutHost) string {
				return "doctor: claude_plugins plugin callmeter enabled (callmeter@professor) in " + h.path +
					", but claude.plugins does not list it — run pfm install --yes\n"
			},
			warnings: 1,
		},
		{
			// claude.plugins unset: the config's default list, planned like the key set to it.
			name:    "checkout unlisted plugin disabled, list unset",
			build:   func(h *checkoutHost) { h.build = fromClone(h.home, h.root) },
			arrange: unlisted(false),
		},
		{
			name:    "checkout cache behind",
			arrange: behind,
			want: func(h *checkoutHost) string {
				return h.fail("cache in " + record(h) + " records version 1.0.0 (scope user), checkout " +
					h.checkout(lead) + " is 2.0.0 — run pfm install --yes")
			},
			failures: 1,
		},
		{
			// Claude reads a checkout copy in place, never this snapshot: no gap.
			name: "checkout cache differs",
			arrange: func(h *checkoutHost) {
				writeDoctorCache(h.t, h.store, doctorPluginIDs[0], "1.0.0", map[string]string{
					pluginManifest: `{"old":1}`, filepath.Join("node_modules", "dep.js"): "x", ".orphaned_at": "1",
				})
			},
		},
		{
			// The checkout's version cannot be read, so the record is never compared.
			name:    "checkout cache unreadable",
			arrange: func(h *checkoutHost) { h.writeManifests(lead, "{") },
			want: func(h *checkoutHost) string {
				return "doctor: claude_plugins could not read the plugin cache: plugin " + doctorPluginIDs[0] +
					" cache: parse " + filepath.Join(h.checkout(lead), pluginManifest) + ": unexpected end of JSON input\n"
			},
			failures: 1,
		},
		{
			name:    "checkout cache unversioned",
			arrange: func(h *checkoutHost) { h.writeManifests(lead, "{}") },
			want: func(h *checkoutHost) string {
				manifest := filepath.Join(h.checkout(lead), pluginManifest)
				return h.fail("cache in " + record(h) + " cannot be checked: " + manifest +
					" names no version, and Claude caches by version — add a version to " + manifest +
					", then run pfm install --yes")
			},
			failures: 1,
		},
		{
			// Not installed is the one gap: its install is the repair.
			name: "checkout cache behind with its snapshot gone",
			arrange: func(h *checkoutHost) {
				behind(h)
				must(h.t, os.RemoveAll(filepath.Join(h.store, "plugins", "cache", doctorPluginIDs[0])))
			},
			want: func(h *checkoutHost) string {
				return h.fail("not installed in " + h.store + " — run pfm install --yes")
			},
			failures: 1,
		},
		{
			name:  "checkout marketplace empty",
			build: marketplace(nil),
			want: func(h *checkoutHost) string {
				return "doctor: claude_plugins the marketplace plugin list " +
					filepath.Join(h.build.SourceRepo, ".claude-plugin", "marketplace.json") +
					" lists no plugins — repair it, then run pfm install --yes\n"
			},
			failures: 1,
		},
		{
			// The successor cannot be installed, so install keeps the retired id: no row says uninstall it.
			name: "checkout successor blocked",
			arrange: func(h *checkoutHost) {
				h.enabled[retiredID], h.enabled[doctorPluginIDs[0]] = true, false
				must(h.t, os.RemoveAll(filepath.Join(h.root, lead)))
			},
			want: func(h *checkoutHost) string {
				return h.fail("not enabled in "+h.path+
					" (its install record holds version 1.0.0, which may be behind its marketplace) — run pfm install --yes; "+
					"if it keeps failing, claude.plugins entry \""+lead+"\" is a bare name: pfm installs it from the "+
					"professor marketplace github.com/rezzminator/professor — fix or remove the entry in claude.plugins "+
					"if that marketplace does not list it") +
					"doctor: claude_plugins FAIL plugin " + lead +
					" is not installed with claude.pluginSource checkout: no checkout at " +
					filepath.Join(h.checkout(lead), pluginManifest) +
					" (claude.pluginCheckoutRoot) — check the plugin out where named, or set " +
					"claude.pluginCheckoutRoot, then run pfm install --yes\n"
			},
			failures: 2,
		},
		{
			// The clone gained the successor's submodule and nobody initialised it: the retired id still runs.
			name: "checkout successor waits for its submodule",
			arrange: func(h *checkoutHost) {
				h.enabled[retiredID], h.enabled[doctorPluginIDs[0]] = true, false
				h.build.CheckoutRoot, h.build.SourceRepo = "", cloneWithUninitialised(h.t, h.home, h.root, names, lead)
			},
			want: func(h *checkoutHost) string {
				return "doctor: claude_plugins plugin " + lead +
					" is not installed with claude.pluginSource checkout: submodule plugins/" + lead +
					" is not initialised in " + h.build.SourceRepo + ": run git submodule update --init plugins/" + lead +
					" there — check the plugin out where named, or set claude.pluginCheckoutRoot, then run " +
					"pfm install --yes\n"
			},
			warnings: 1,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			h := &checkoutHost{
				t: t, home: home, store: filepath.Join(home, ".claude"), root: filepath.Join(home, "src"),
				path: filepath.Join(home, ".claude", "settings.json"), enabled: map[string]bool{},
			}
			h.build = installer.ClaudePluginBuild{
				FromCheckout: true, Home: home, CheckoutRoot: h.root, Plugins: pfmconfig.DefaultClaudePlugins(),
			}
			if test.build != nil {
				test.build(h)
			}
			// Each copy holds its checkout's content.
			for _, name := range append(slices.Clone(names), "callmeter") {
				h.writeManifests(name, `{"version":"1.0.0"}`)
			}
			for _, id := range doctorPluginIDs {
				h.enabled[id] = true
			}
			h.install(doctorPluginIDs)
			if test.arrange != nil {
				test.arrange(h)
			}
			writeEnabledPlugins(t, h.path, h.enabled)
			want := "doctor: claude_plugins ok\n"
			if test.want != nil {
				want = test.want(h)
			}
			retired := map[string][]string{lead: {retiredID}}
			checkPlugins(t, h.store, h.build, retired, want, test.warnings, test.failures)
		})
	}
}

// TestDoctorClaudePluginBuild: doctor checks the plugins of the build install
// ensures — claude.pluginCheckoutRoot and the list from config, and the source
// clone install recorded in its marker, whose plugins/ a checkout host reads
// when the key is unset. The default clone and a recorded clone that moved
// away are states of TestClaudePluginsDoctorChecksTheBuildsCopies.
func TestDoctorClaudePluginBuild(t *testing.T) {
	plugins := []pfmconfig.ClaudePlugin{{ID: "callmeter"}}
	home := t.TempDir()
	clone := filepath.Join(home, "src", "professor")
	mkdir(t, clone)
	// The marker is written the way install records its clone.
	must(t, paths.WriteSourceRepoMarker(home, clone))
	// The marker records the clone's physical path.
	clone = mustValue(filepath.EvalSymlinks(clone))(t)
	build := doctorClaudePluginBuild(home, pfmconfig.Claude{
		PluginCheckoutRoot: "/opt/plugins", PluginSource: pfmconfig.PluginSourceCheckout, Plugins: plugins,
	})
	release := doctorClaudePluginBuild(home, pfmconfig.Claude{PluginSource: pfmconfig.PluginSourceRelease})
	if release.FromCheckout {
		t.Fatalf("claude.pluginSource release: build = %+v, want FromCheckout false", release)
	}
	if !build.FromCheckout || build.Home != home || build.CheckoutRoot != "/opt/plugins" ||
		!reflect.DeepEqual(build.Plugins, plugins) || build.SourceRepo != clone || build.SourceRepoErr != nil {
		t.Fatalf("build = %+v, want source clone %q", build, clone)
	}
}

// TestClaudePluginsDoctorChecksTheCallmeterBinary: an enabled callmeter checkout
// copy runs the binary its wrapper finds at {CALLMETER_HOME}/bin/{plugin.json
// version}/callmeter; on a checkout host doctor fails when the binary install
// placed there is gone, naming the path and the repair.
func TestClaudePluginsDoctorChecksTheCallmeterBinary(t *testing.T) {
	const failed = "doctor: claude_plugins FAIL plugin callmeter@professor binary "
	for _, test := range []struct {
		name     string
		mode     os.FileMode // 0: no binary
		want     func(binary string) string
		failures int
	}{
		{name: "present", mode: 0o700, want: func(string) string { return "doctor: claude_plugins ok\n" }},
		{name: "missing", failures: 1, want: func(binary string) string {
			return failed + binary + " missing: its wrapper would download a release binary, which an unreleased " +
				"version fails — run pfm install --yes\n"
		}},
		{name: "not executable", mode: 0o600, failures: 1, want: func(binary string) string {
			return failed + binary + " is not an executable file — run pfm install --yes\n"
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			store := filepath.Join(home, ".claude")
			root := filepath.Join(home, "src")
			callmeterHome := filepath.Join(home, "callmeter-state")
			env := &paths.MapEnv{Values: map[string]string{"CALLMETER_HOME": callmeterHome}}
			for _, directory := range []string{
				filepath.Join(root, "callmeter", "plugins", "callmeter"),
				filepath.Join(home, ".local", "share", "professor-dev", "plugins", "callmeter"),
			} {
				writeFile(t, filepath.Join(directory, pluginManifest), `{"version":"0.3.0"}`)
			}
			binary := filepath.Join(callmeterHome, "bin", "0.3.0", "callmeter")
			if test.mode != 0 {
				mkdir(t, filepath.Dir(binary))
				must(t, testjail.WriteExecutableNeverRun(binary, []byte("#!/bin/sh\n"), 0o700))
				must(t, os.Chmod(binary, test.mode))
			}
			writeEnabledPlugins(t, filepath.Join(store, "settings.json"), map[string]bool{"callmeter@professor": true})
			writeDoctorInstalledPlugins(t, store, "callmeter@professor")
			writeDoctorCache(t, store, "callmeter@professor", "0.3.0",
				map[string]string{pluginManifest: `{"version":"0.3.0"}`})
			build := installer.ClaudePluginBuild{
				FromCheckout: true, Home: home, CheckoutRoot: root,
				Plugins: []pfmconfig.ClaudePlugin{{ID: "callmeter"}},
			}
			var out bytes.Buffer
			tally := &doctorTally{}
			printClaudePluginsDoctor(&out, store, env, build, nil, tally)
			wantDoctor(t, out.String(), tally, test.want(binary), 0, test.failures)
		})
	}
}

func TestEngineSyncHookDoctor(t *testing.T) {
	omitted := "doctor: claude.plugins omits engine-sync — no hook rebuilds the Codex and OpenCode mirrors; " +
		"add engine-sync to claude.plugins\n"
	listed := func(ids ...string) []pfmconfig.ClaudePlugin {
		var plugins []pfmconfig.ClaudePlugin
		for _, id := range ids {
			plugins = append(plugins, pfmconfig.ClaudePlugin{ID: id})
		}
		return plugins
	}
	for _, test := range []struct {
		name     string
		plugins  []pfmconfig.ClaudePlugin
		want     string
		warnings int
	}{
		{"the default list is silent", pfmconfig.DefaultClaudePlugins(), "", 0},
		{"set list without engine-sync warns", listed("handoff-compaction"), omitted, 1},
		{"set empty list warns", nil, omitted, 1},
		{"set list with a lookalike name warns", listed("engine-sync-extra"), omitted, 1},
		{"set list with bare engine-sync is silent", listed("engine-sync"), "", 0},
		{"set list with engine-sync@market is silent", listed("cache-live-control", "engine-sync@market"), "", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			tally := &doctorTally{}
			printEngineSyncHookDoctor(&out, test.plugins, tally)
			wantDoctor(t, out.String(), tally, test.want, test.warnings, 0)
		})
	}
}
