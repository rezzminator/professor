package doctor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

var doctorPluginIDs = []string{
	"cache-live-control@professor",
	"handoff-compaction@professor",
	"thinking-harder@professor",
	"god-speed@professor",
	"engine-sync@professor",
	"flights@professor",
	"professor@professor",
}

var releaseTargets = installer.ClaudePluginTargets(
	installer.ClaudePluginBuild{Plugins: pfmconfig.DefaultClaudePlugins()},
)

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
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Version int                         `json:"version"`
		Plugins map[string][]map[string]any `json:"plugins"`
	}
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	for _, entry := range record.Plugins[id] {
		entry["version"] = version
		installPath, _ := entry["installPath"].(string)
		for rel, content := range files {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(installPath, rel)), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(installPath, rel), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if raw, err = json.Marshal(record); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// writeDoctorInstalledPlugins records ids in dir's plugins/installed_plugins.json
// the way claude does, each a user entry with an installPath that exists.
func writeDoctorInstalledPlugins(t *testing.T, dir string, ids ...string) {
	t.Helper()
	plugins := map[string]any{}
	for _, id := range ids {
		installPath := filepath.Join(dir, "plugins", "cache", id)
		if err := os.MkdirAll(installPath, 0o700); err != nil {
			t.Fatal(err)
		}
		plugins[id] = []any{map[string]any{"scope": "user", "installPath": installPath}}
	}
	raw, err := json.Marshal(map[string]any{"version": 2, "plugins": plugins})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugins", "installed_plugins.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestClaudePluginsDoctorNamesAPluginItCannotInstall: a listed third-party id whose marketplace
// Claude Code does not know and whose entry has no source is one warning naming it, the reason
// and the repair, in place of the generic "run pfm install --yes" lines that would not help, even
// beside the skipped row of a store with no settings.json; with a source it is the generic lines;
// an id installed and enabled needs no marketplace; and an unreadable marketplace record is a
// failure for the ids that need it while every other listed plugin is still checked.
func TestClaudePluginsDoctorNamesAPluginItCannotInstall(t *testing.T) {
	cannot := "doctor: claude_plugins plugin typesafe@typesafe-ai cannot be installed: marketplace typesafe-ai" +
		" is not known to Claude Code and its claude.plugins entry has no source — " +
		installer.ClaudePluginUnresolvedFix + "\n"
	for _, test := range []struct {
		name               string
		plugin             pfmconfig.ClaudePlugin
		noSettings         bool
		known              string
		want               func(path, store string) string
		warnings, failures int
		ignored            ignoredPlugins
	}{
		{
			"no source",
			pfmconfig.ClaudePlugin{ID: "typesafe@typesafe-ai"},
			false, `{"some-other":{}}`,
			func(string, string) string { return cannot }, 1, 0, nil,
		},
		{
			"no source, the plugin ignored",
			pfmconfig.ClaudePlugin{ID: "typesafe@typesafe-ai"},
			false, `{"some-other":{}}`,
			func(string, string) string { return "doctor: claude_plugins ok\n" }, 0, 0,
			ignoredPlugins{"typesafe"},
		},
		{
			"no source and no settings.json",
			pfmconfig.ClaudePlugin{ID: "typesafe@typesafe-ai"},
			true, `{"some-other":{}}`,
			func(path, _ string) string {
				// Nothing is enabled in a store never set up: the installed id needs its marketplace too.
				return "doctor: claude_plugins skipped: no settings.json at " + path + " (store never set up)\n" + cannot +
					"doctor: claude_plugins plugin installed@gone-market cannot be installed: marketplace gone-market" +
					" is not known to Claude Code and its claude.plugins entry has no source — " +
					installer.ClaudePluginUnresolvedFix + "\n"
			}, 2, 0, nil,
		},
		{"with a source", pfmconfig.ClaudePlugin{ID: "typesafe@typesafe-ai", Source: "typesafe-ai/skills"}, false, `{"some-other":{}}`, func(path, store string) string {
			return "doctor: claude_plugins plugin typesafe@typesafe-ai not enabled in " + path + " — run pfm install --yes\n" +
				"doctor: claude_plugins plugin typesafe@typesafe-ai not installed in " + store + " — run pfm install --yes\n"
		}, 2, 0, nil},
		{
			"an unreadable marketplace record",
			pfmconfig.ClaudePlugin{ID: "thinking-harder"},
			false, `{`,
			func(path, store string) string {
				return "doctor: claude_plugins could not read the plugin records in " + store + ": parse " +
					filepath.Join(store, "plugins", "known_marketplaces.json") + ": unexpected end of JSON input\n" +
					"doctor: claude_plugins plugin thinking-harder@professor not enabled in " + path + " — " + bareNameFix("thinking-harder") + "\n" +
					"doctor: claude_plugins plugin thinking-harder@professor not installed in " + store + " — " + bareNameFix("thinking-harder") + "\n" +
					"doctor: claude_plugins plugin typesafe@typesafe-ai cannot be checked: marketplace typesafe-ai cannot be looked up" +
					" while the plugin records are unreadable, and its claude.plugins entry has no source — " +
					"repair the unreadable file named above, then run pfm doctor again\n"
			}, 3, 1, nil,
		},
		{
			"a marketplace record of the wrong type",
			pfmconfig.ClaudePlugin{ID: "typesafe@typesafe-ai", Source: "typesafe-ai/skills"},
			false, `[]`,
			func(path, store string) string {
				// The one unreadable file behind both reads is one failure.
				wrongType := json.Unmarshal([]byte(`[]`), &map[string]json.RawMessage{})
				return "doctor: claude_plugins could not read the plugin records in " + store + ": parse " +
					filepath.Join(store, "plugins", "known_marketplaces.json") + ": " + wrongType.Error() + "\n" +
					"doctor: claude_plugins plugin typesafe@typesafe-ai not enabled in " + path + " — run pfm install --yes\n" +
					"doctor: claude_plugins plugin typesafe@typesafe-ai not installed in " + store + " — run pfm install --yes\n"
			}, 2, 1, nil,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := t.TempDir()
			path := filepath.Join(store, "settings.json")
			if !test.noSettings {
				raw, _ := json.Marshal(map[string]any{"enabledPlugins": map[string]bool{"installed@gone-market": true}})
				if err := os.WriteFile(path, raw, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			writeDoctorInstalledPlugins(t, store, "installed@gone-market")
			if err := os.WriteFile(
				filepath.Join(store, "plugins", "known_marketplaces.json"),
				[]byte(test.known),
				0o600,
			); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			tally := &doctorTally{ignored: test.ignored}
			plugins := []pfmconfig.ClaudePlugin{test.plugin, {ID: "installed@gone-market"}}
			if test.known == `{` {
				plugins = append(plugins, pfmconfig.ClaudePlugin{ID: "typesafe@typesafe-ai"})
			}
			build := installer.ClaudePluginBuild{Plugins: plugins}
			printClaudePluginsDoctor(&out, store, &paths.MapEnv{}, build, nil, tally)
			want := test.want(path, store)
			if out.String() != want || tally.warnings != test.warnings || tally.failures != test.failures {
				t.Fatalf("got %q tally=%+v\nwant %q warnings=%d failures=%d",
					out.String(), tally, want, test.warnings, test.failures)
			}
		})
	}
}

func TestClaudePluginsDoctorStore(t *testing.T) {
	for _, state := range []string{
		"clean", "disabled", "disabled at an old version", "uninstalled", "absent", "settings unreadable", "record unreadable",
		"unmanaged duplicate", "managed plus a stranger", "foreign marketplace", "marketplaces unreadable",
	} {
		t.Run(state, func(t *testing.T) {
			store := t.TempDir()
			path := filepath.Join(store, "settings.json")
			enabled := map[string]bool{}
			for _, id := range doctorPluginIDs {
				enabled[id] = true
			}
			if state == "disabled" || state == "disabled at an old version" {
				enabled[doctorPluginIDs[1]] = false
			}
			if state == "unmanaged duplicate" {
				enabled["tinsel@professor"] = true
				enabled["tinsel@elsewhere"] = true
				enabled["callmeter@professor"] = true
				enabled["solo@one"] = true
				enabled["solo@two"] = false
			}
			if state == "managed plus a stranger" {
				enabled["cache-live-control@elsewhere"] = true
			}
			if state != "absent" {
				raw, _ := json.Marshal(map[string]any{"enabledPlugins": enabled})
				if err := os.WriteFile(path, raw, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			writeDoctorInstalledPlugins(t, store, doctorPluginIDs...)
			marketplaces := filepath.Join(store, "plugins", "known_marketplaces.json")
			switch state {
			case "disabled at an old version":
				writeDoctorCache(t, store, doctorPluginIDs[1], "0.9.0", nil)
			case "uninstalled":
				writeDoctorInstalledPlugins(
					t,
					store,
					doctorPluginIDs[0],
					doctorPluginIDs[2],
					doctorPluginIDs[3],
					doctorPluginIDs[4],
					doctorPluginIDs[5],
					doctorPluginIDs[6],
				)
			case "settings unreadable":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			case "record unreadable":
				if err := os.WriteFile(
					filepath.Join(store, "plugins", "installed_plugins.json"),
					[]byte("{"),
					0o600,
				); err != nil {
					t.Fatal(err)
				}
			case "foreign marketplace":
				raw, _ := json.Marshal(map[string]any{
					"professor": map[string]any{
						"source": map[string]any{"source": "github", "repo": "someone-else/professor"},
					},
					"callmeter": map[string]any{
						"source": map[string]any{"source": "github", "repo": "someone-else/callmeter"},
					},
				})
				if err := os.WriteFile(marketplaces, raw, 0o600); err != nil {
					t.Fatal(err)
				}
			case "marketplaces unreadable":
				if err := os.WriteFile(marketplaces, []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want := "doctor: claude_plugins ok\n"
			warnings, failures := 0, 0
			switch state {
			case "disabled":
				warnings = 1
				want = "doctor: claude_plugins plugin " + doctorPluginIDs[1] + " not enabled in " + path + " — " +
					bareNameFix("handoff-compaction") + "\n"
			case "disabled at an old version":
				warnings = 1
				want = "doctor: claude_plugins plugin " + doctorPluginIDs[1] + " not enabled in " + path +
					" (its install record holds version 0.9.0, which may be behind its marketplace) — " +
					bareNameFix("handoff-compaction") + "\n"
			case "uninstalled":
				warnings = 1
				want = "doctor: claude_plugins plugin " + doctorPluginIDs[1] + " not installed in " + store + " — " +
					bareNameFix("handoff-compaction") + "\n"
			case "absent":
				_, err := installer.ClaudePluginGaps(path, releaseTargets, nil)
				want = fmt.Sprintf("doctor: claude_plugins skipped: %v (store never set up)\n", err)
			case "settings unreadable":
				failures = 1
				_, err := installer.ClaudePluginGaps(path, releaseTargets, nil)
				want = fmt.Sprintf("doctor: claude_plugins could not read %s: %v\n", path, err)
			case "record unreadable":
				failures = 1
				_, err := installer.ClaudePluginsNotInstalled(store, releaseTargets)
				want = fmt.Sprintf(
					"doctor: claude_plugins could not read %s: %v\n",
					filepath.Join(store, "plugins", "installed_plugins.json"),
					err,
				)
			case "unmanaged duplicate":
				warnings = 1
				want = "doctor: claude_plugins plugin tinsel enabled twice (tinsel@elsewhere and tinsel@professor) in " + path +
					" — keep one copy: claude plugin disable each other key\n"
			case "managed plus a stranger":
				warnings = 1
				want = "doctor: claude_plugins plugin cache-live-control enabled twice (cache-live-control@elsewhere and " +
					doctorPluginIDs[0] + ") in " + path + " — keep one copy: claude plugin disable each other key\n"
			case "foreign marketplace":
				// One marketplace serves every plugin of ours, so each is named; pfm install re-points it.
				warnings, want = len(doctorPluginIDs), ""
				for _, id := range doctorPluginIDs {
					want += "doctor: claude_plugins plugin " + id + " marketplace professor in " + marketplaces +
						" points at someone-else/professor, want rezzminator/professor — run pfm install --yes\n"
				}
			case "marketplaces unreadable":
				failures = 1
				_, err := installer.ClaudePluginMarketplaceGaps(store, releaseTargets)
				want = fmt.Sprintf("doctor: claude_plugins could not read %s: %v\n", marketplaces, err)
			}
			var out bytes.Buffer
			tally := &doctorTally{}
			printClaudePluginsDoctor(
				&out,
				store,
				&paths.MapEnv{},
				installer.ClaudePluginBuild{Plugins: pfmconfig.DefaultClaudePlugins()},
				nil,
				tally,
			)
			if out.String() != want || tally.warnings != warnings || tally.failures != failures {
				t.Fatalf(
					"got %q tally=%+v want %q warnings=%d failures=%d",
					out.String(),
					tally,
					want,
					warnings,
					failures,
				)
			}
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
		name     string
		checkout bool
		mark     string
		note     string
	}{
		{"release", false, "", ""},
		{"checkout source without a checkout", true, "FAIL ", "doctor: claude_plugins FAIL plugin agent-efort is not installed" +
			" with claude.pluginSource checkout: claude.pluginCheckoutRoot unset and no source clone — " +
			"check the plugin out where named, or set claude.pluginCheckoutRoot, then run pfm install --yes\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := t.TempDir()
			path := filepath.Join(store, "settings.json")
			raw, _ := json.Marshal(map[string]any{"enabledPlugins": map[string]bool{}})
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(store, "plugins"), 0o700); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			tally := &doctorTally{}
			printClaudePluginsDoctor(&out, store, &paths.MapEnv{}, installer.ClaudePluginBuild{
				FromCheckout: test.checkout, Home: t.TempDir(), Plugins: []pfmconfig.ClaudePlugin{{ID: "agent-efort"}},
			}, nil, tally)
			want := "doctor: claude_plugins " + test.mark + "plugin agent-efort@professor not enabled in " + path + " — " +
				bareNameFix(
					"agent-efort",
				) + "\n" +
				"doctor: claude_plugins " + test.mark + "plugin agent-efort@professor not installed in " + store + " — " +
				bareNameFix(
					"agent-efort",
				) + "\n" + test.note
			warnings, failures := 2, 0
			if test.mark != "" {
				warnings, failures = 0, 3
			}
			if out.String() != want || tally.warnings != warnings || tally.failures != failures {
				t.Fatalf(
					"got %q tally=%+v\nwant %q warnings=%d failures=%d",
					out.String(),
					tally,
					want,
					warnings,
					failures,
				)
			}
		})
	}
}

// TestClaudePluginsDoctorNamesIdsWhilePluginRecordsAreUnreadable: the ids a listed entry needs a
// known marketplace for come from claude.plugins, not from the unreadable records, so doctor names
// each one it cannot verify beside the failure naming the file: a settings.json that is unreadable
// as well, and the one id the readable records show enabled and installed, change nothing about
// that; an id with a source needs no known marketplace and is never named here.
func TestClaudePluginsDoctorNamesIdsWhilePluginRecordsAreUnreadable(t *testing.T) {
	cannotCheck := func(id, marketplace string) string {
		return "doctor: claude_plugins plugin " + id + " cannot be checked: marketplace " + marketplace +
			" cannot be looked up while the plugin records are unreadable, and its claude.plugins entry has no source — " +
			"repair the unreadable file named above, then run pfm doctor again\n"
	}
	for _, state := range []string{"known_marketplaces.json unreadable", "settings.json unreadable"} {
		t.Run(state, func(t *testing.T) {
			store := t.TempDir()
			path := filepath.Join(store, "settings.json")
			known := filepath.Join(store, "plugins", "known_marketplaces.json")
			raw, _ := json.Marshal(map[string]any{"enabledPlugins": map[string]bool{"fine@fine-market": true}})
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			writeDoctorInstalledPlugins(t, store, "fine@fine-market")
			if err := os.WriteFile(known, []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			var want string
			var unreadable error
			if state == "settings.json unreadable" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
				_, unreadable = installer.ClaudePluginGaps(path, nil, nil)
			}
			plugins := []pfmconfig.ClaudePlugin{
				{ID: "first@one-market"},
				{ID: "fine@fine-market"},
				{ID: "sourced@two-market", Source: "o/two"},
				{ID: "last@three-market"},
			}
			build := installer.ClaudePluginBuild{Plugins: plugins}
			var out bytes.Buffer
			tally := &doctorTally{}
			printClaudePluginsDoctor(&out, store, &paths.MapEnv{}, build, nil, tally)
			_, recordErr := installer.ClaudePluginsUnresolved(store, installer.ClaudePluginTargets(build))
			records := "doctor: claude_plugins could not read the plugin records in " + store + ": " + recordErr.Error() + "\n"
			first, fine, last := cannotCheck("first@one-market", "one-market"),
				cannotCheck("fine@fine-market", "fine-market"), cannotCheck("last@three-market", "three-market")
			switch state {
			case "known_marketplaces.json unreadable":
				want = records +
					"doctor: claude_plugins plugin sourced@two-market not enabled in " + path + " — run pfm install --yes\n" +
					"doctor: claude_plugins plugin sourced@two-market not installed in " + store + " — run pfm install --yes\n" +
					first + last
				if tally.warnings != 4 || tally.failures != 1 {
					t.Fatalf("tally=%+v, want 4 warnings 1 failure\n%s", tally, out.String())
				}
			case "settings.json unreadable":
				want = records + first + fine + last +
					"doctor: claude_plugins could not read " + path + ": " + unreadable.Error() + "\n"
				if tally.warnings != 3 || tally.failures != 2 {
					t.Fatalf("tally=%+v, want 3 warnings 2 failures\n%s", tally, out.String())
				}
			}
			if out.String() != want {
				t.Fatalf("got %q\nwant %q", out.String(), want)
			}
		})
	}
}

func TestClaudePluginsDoctorDedupesMissingTailThroughSymlinkedParent(t *testing.T) {
	root := t.TempDir()
	physical := filepath.Join(root, "physical")
	if err := os.Mkdir(physical, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(physical, alias); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	if !firstVisit(seen, filepath.Join(alias, "settings.json")) ||
		firstVisit(seen, filepath.Join(physical, "settings.json")) || len(seen) != 1 {
		t.Fatalf("missing settings target visited more than once: %v", seen)
	}
}

// TestClaudePluginsDoctorChecksTheBuildsCopies: claude.pluginSource checkout
// with its checkouts checks the {name}@professor ids and their copies — each gap of a
// listed plugin a FAIL — a plugin with no checkout names its reason and fails,
// an enabled id of the retired lists is named with its successor, and a
// marketplace plugin claude.plugins does not list is checked
// installed with no copy enabled, a warning when enabled.
func TestClaudePluginsDoctorChecksTheBuildsCopies(t *testing.T) {
	names := []string{
		"cache-live-control",
		"handoff-compaction",
		"thinking-harder",
		"god-speed",
		"engine-sync",
		"flights",
		"professor",
	}
	for _, state := range []string{
		"checkout clean", "checkout retired copy enabled", "checkout copy symlinked", "checkout copy missing", "checkout fallback",
		"checkout from the default source clone", "checkout source clone moved away", "checkout copy differs",
		"checkout unlisted plugin disabled", "checkout unlisted plugin enabled", "checkout unlisted plugin disabled, list unset",
		"checkout cache behind", "checkout cache differs",
		"checkout cache unreadable", "checkout cache unversioned", "checkout cache behind with its snapshot gone",
		"checkout marketplace empty", "checkout successor blocked", "checkout successor waits for its submodule",
	} {
		t.Run(state, func(t *testing.T) {
			home := t.TempDir()
			store := filepath.Join(home, ".claude")
			root := filepath.Join(home, "src")
			build := installer.ClaudePluginBuild{
				FromCheckout: true, Home: home, CheckoutRoot: root, Plugins: pfmconfig.DefaultClaudePlugins(),
			}
			if state == "checkout from the default source clone" {
				// No marker and no key: the clone at the default path holds the checkouts.
				root = filepath.Join(home, ".professor", "plugins")
				build = doctorClaudePluginBuild(
					home,
					pfmconfig.Claude{
						PluginSource: pfmconfig.PluginSourceCheckout,
						Plugins:      pfmconfig.DefaultClaudePlugins(),
					},
				)
			}
			if state == "checkout fallback" {
				// No marker, no key and no clone at the default path: the checkouts under src/ are not looked at.
				build = doctorClaudePluginBuild(
					home,
					pfmconfig.Claude{
						PluginSource: pfmconfig.PluginSourceCheckout,
						Plugins:      pfmconfig.DefaultClaudePlugins(),
					},
				)
			}
			if state == "checkout source clone moved away" {
				// The copies a prior install enabled stay; the clone it recorded is gone.
				clone := filepath.Join(home, "moved")
				if err := os.MkdirAll(clone, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := paths.WriteSourceRepoMarker(home, clone); err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(clone); err != nil {
					t.Fatal(err)
				}
				build = doctorClaudePluginBuild(
					home,
					pfmconfig.Claude{
						PluginSource: pfmconfig.PluginSourceCheckout,
						Plugins:      pfmconfig.DefaultClaudePlugins(),
					},
				)
				if build.SourceRepoErr == nil {
					t.Fatalf("build = %+v, want the moved clone's resolve error", build)
				}
			}
			if state == "checkout unlisted plugin disabled, list unset" {
				// claude.plugins unset: the config's default list, planned like the key set to it.
				build = doctorClaudePluginBuild(
					home,
					pfmconfig.Claude{
						PluginCheckoutRoot: root,
						PluginSource:       pfmconfig.PluginSourceCheckout,
						Plugins:            pfmconfig.DefaultClaudePlugins(),
					},
				)
			}
			unlisted := strings.HasPrefix(state, "checkout unlisted")
			if unlisted {
				// The source clone's marketplace lists callmeter, which claude.plugins does not.
				build.SourceRepo = filepath.Join(home, "clone")
				entries := []any{}
				for _, name := range append(slices.Clone(names), "callmeter") {
					entries = append(entries, map[string]any{"name": name, "source": "./plugins/" + name})
				}
				manifest, _ := json.Marshal(map[string]any{"name": "professor", "plugins": entries})
				if err := os.MkdirAll(filepath.Join(build.SourceRepo, ".claude-plugin"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(
					filepath.Join(build.SourceRepo, ".claude-plugin", "marketplace.json"),
					manifest,
					0o600,
				); err != nil {
					t.Fatal(err)
				}
			}
			if state == "checkout marketplace empty" {
				build.SourceRepo = filepath.Join(home, "clone")
				if err := os.MkdirAll(filepath.Join(build.SourceRepo, ".claude-plugin"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(
					filepath.Join(build.SourceRepo, ".claude-plugin", "marketplace.json"),
					[]byte(`{"plugins":[]}`), 0o600,
				); err != nil {
					t.Fatal(err)
				}
			}
			mirror := func(name string) string {
				return filepath.Join(home, ".local", "share", "professor-dev", "plugins", name)
			}
			// Each copy holds its checkout's content.
			for _, name := range append(slices.Clone(names), "callmeter") {
				content := `{"version":"1.0.0"}`
				if state == "checkout cache unversioned" && name == names[0] {
					content = "{}"
				}
				for _, dir := range []string{filepath.Join(root, name, "plugins", name), mirror(name)} {
					if err := os.MkdirAll(filepath.Join(dir, ".claude-plugin"), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(
						filepath.Join(dir, ".claude-plugin", "plugin.json"),
						[]byte(content),
						0o600,
					); err != nil {
						t.Fatal(err)
					}
				}
			}
			switch state {
			case "checkout copy symlinked":
				if err := os.RemoveAll(mirror(names[0])); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(root, names[0], "plugins", names[0]), mirror(names[0])); err != nil {
					t.Fatal(err)
				}
			case "checkout copy missing":
				if err := os.RemoveAll(mirror(names[0])); err != nil {
					t.Fatal(err)
				}
			case "checkout copy differs":
				if err := os.WriteFile(
					filepath.Join(mirror(names[0]), ".claude-plugin", "plugin.json"),
					[]byte("{\"old\":1}"),
					0o600,
				); err != nil {
					t.Fatal(err)
				}
			}
			enabled := map[string]bool{}
			ensured := doctorPluginIDs
			for _, id := range ensured {
				enabled[id] = true
			}
			// retiredPlugins is the retired lists' claudePlugins, its one id enabled in one state.
			const retiredID = "old-cache@old-cache"
			retiredPlugins := map[string][]string{names[0]: {retiredID}}
			if state == "checkout retired copy enabled" {
				enabled[retiredID] = true
			}
			if state == "checkout successor blocked" {
				// The successor cannot be installed, so install keeps the retired id: no row says uninstall it.
				enabled[retiredID], enabled[doctorPluginIDs[0]] = true, false
				if err := os.RemoveAll(filepath.Join(root, names[0])); err != nil {
					t.Fatal(err)
				}
			}
			if state == "checkout successor waits for its submodule" {
				// The clone gained the successor's submodule and nobody initialised it: the retired id still runs.
				enabled[retiredID], enabled[doctorPluginIDs[0]] = true, false
				build.CheckoutRoot, build.SourceRepo = "", cloneWithUninitialised(t, home, root, names, names[0])
			}
			if unlisted {
				enabled["callmeter@professor"] = state == "checkout unlisted plugin enabled"
				ensured = append(slices.Clone(ensured), "callmeter@professor")
			}
			if err := os.MkdirAll(filepath.Join(store, "plugins"), 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(store, "settings.json")
			raw, _ := json.Marshal(map[string]any{"enabledPlugins": enabled})
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			writeDoctorInstalledPlugins(t, store, ensured...)
			manifest := filepath.Join(".claude-plugin", "plugin.json")
			for _, id := range ensured {
				// Claude's snapshot of each copy holds its checkout's content; only a local copy's is checked.
				writeDoctorCache(t, store, id, "1.0.0", map[string]string{manifest: `{"version":"1.0.0"}`})
			}
			cache := filepath.Join(store, "plugins", "cache", doctorPluginIDs[0])
			checkout := filepath.Join(root, names[0], "plugins", names[0])
			switch state {
			case "checkout cache behind", "checkout cache behind with its snapshot gone":
				// The checkout moved to 2.0.0; Claude still records its 1.0.0 snapshot.
				for _, dir := range []string{checkout, mirror(names[0])} {
					if err := os.WriteFile(
						filepath.Join(dir, manifest),
						[]byte(`{"version":"2.0.0"}`),
						0o600,
					); err != nil {
						t.Fatal(err)
					}
				}
				writeDoctorCache(
					t,
					store,
					doctorPluginIDs[0],
					"1.0.0",
					map[string]string{manifest: `{"version":"2.0.0"}`},
				)
				if state == "checkout cache behind with its snapshot gone" {
					// Not installed is the one gap: its install is the repair.
					if err := os.RemoveAll(cache); err != nil {
						t.Fatal(err)
					}
				}
			case "checkout cache unreadable":
				// The checkout's version cannot be read, so the record is never compared.
				for _, dir := range []string{checkout, mirror(names[0])} {
					if err := os.WriteFile(filepath.Join(dir, manifest), []byte("{"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			case "checkout cache differs":
				// Claude reads a checkout copy in place, never this snapshot: no gap.
				writeDoctorCache(t, store, doctorPluginIDs[0], "1.0.0", map[string]string{
					manifest: "{\"old\":1}", filepath.Join("node_modules", "dep.js"): "x", ".orphaned_at": "1",
				})
			}
			want, warnings, failures := "doctor: claude_plugins ok\n", 0, 0
			switch state {
			case "checkout marketplace empty":
				want, failures = "doctor: claude_plugins the marketplace plugin list "+
					filepath.Join(build.SourceRepo, ".claude-plugin", "marketplace.json")+
					" lists no plugins — repair it, then run pfm install --yes\n", 1
			case "checkout retired copy enabled":
				want, warnings = "doctor: claude_plugins plugin "+retiredID+" retired (now "+names[0]+
					") but still enabled in "+path+" — claude plugin uninstall "+retiredID+
					" --scope user; if claude.plugins still lists it, replace that entry with "+names[0]+"\n", 1
			case "checkout copy symlinked":
				want, failures = "doctor: claude_plugins FAIL plugin "+doctorPluginIDs[0]+" copy "+mirror(names[0])+
					" is a symlink: Claude refuses plugin files outside its marketplace — run pfm install --yes\n", 1
			case "checkout copy missing":
				want, failures = "doctor: claude_plugins FAIL plugin "+doctorPluginIDs[0]+" copy "+mirror(names[0])+
					" missing — run pfm install --yes\n", 1
			case "checkout copy differs":
				want, failures = "doctor: claude_plugins FAIL plugin "+doctorPluginIDs[0]+" copy "+mirror(names[0])+
					" differs from "+filepath.Join(root, names[0], "plugins", names[0])+" — run pfm install --yes\n", 1
			case "checkout cache behind":
				want, failures = "doctor: claude_plugins FAIL plugin "+doctorPluginIDs[0]+" cache in "+
					filepath.Join(
						store,
						"plugins",
						"installed_plugins.json",
					)+" records version 1.0.0 (scope user), checkout "+
					checkout+" is 2.0.0 — run pfm install --yes\n", 1
			case "checkout cache unreadable":
				want, failures = "doctor: claude_plugins could not read the plugin cache: plugin "+doctorPluginIDs[0]+
					" cache: parse "+filepath.Join(checkout, manifest)+": unexpected end of JSON input\n", 1
			case "checkout cache unversioned":
				record := filepath.Join(store, "plugins", "installed_plugins.json")
				plugin := filepath.Join(checkout, manifest)
				want, failures = "doctor: claude_plugins FAIL plugin "+doctorPluginIDs[0]+" cache in "+record+
					" cannot be checked: "+plugin+" names no version, and Claude caches by version — add a version to "+
					plugin+", then run pfm install --yes\n", 1
			case "checkout cache behind with its snapshot gone":
				want, failures = "doctor: claude_plugins FAIL plugin "+doctorPluginIDs[0]+" not installed in "+store+
					" — run pfm install --yes\n", 1
			case "checkout unlisted plugin enabled":
				want, warnings = "doctor: claude_plugins plugin callmeter enabled (callmeter@professor) in "+path+
					", but claude.plugins does not list it — run pfm install --yes\n", 1
			case "checkout successor blocked":
				want, failures = "doctor: claude_plugins FAIL plugin "+doctorPluginIDs[0]+" not enabled in "+path+
					" (its install record holds version 1.0.0, which may be behind its marketplace) — run pfm install --yes; "+
					"if it keeps failing, claude.plugins entry \""+names[0]+"\" is a bare name: pfm installs it from the "+
					"professor marketplace github.com/rezzminator/professor — fix or remove the entry in claude.plugins "+
					"if that marketplace does not list it\n"+
					"doctor: claude_plugins FAIL plugin "+names[0]+
					" is not installed with claude.pluginSource checkout: no checkout at "+
					filepath.Join(root, names[0], "plugins", names[0], manifest)+
					" (claude.pluginCheckoutRoot) — check the plugin out where named, or set "+
					"claude.pluginCheckoutRoot, then run pfm install --yes\n", 2
			case "checkout successor waits for its submodule":
				want, warnings = "doctor: claude_plugins plugin "+names[0]+
					" is not installed with claude.pluginSource checkout: submodule plugins/"+names[0]+
					" is not initialised in "+build.SourceRepo+": run git submodule update --init plugins/"+names[0]+
					" there — check the plugin out where named, or set claude.pluginCheckoutRoot, then run "+
					"pfm install --yes\n", 1
			case "checkout fallback":
				want, failures = "", len(names)
				for _, name := range names {
					checkout := filepath.Join(home, ".professor", "plugins", name, "plugins", name)
					want += "doctor: claude_plugins FAIL plugin " + name + " is not installed with claude.pluginSource checkout: no checkout at " +
						filepath.Join(
							checkout,
							".claude-plugin",
							"plugin.json",
						) +
						" (the source clone's plugins/; claude.pluginCheckoutRoot unset) — " +
						"check the plugin out where named, or set claude.pluginCheckoutRoot, then run pfm install --yes\n"
				}
			case "checkout source clone moved away":
				want, failures = "doctor: claude_plugins marketplace plugin list unread: source clone unresolved: "+
					build.SourceRepoErr.Error()+" — repair it, then run pfm install --yes\n", len(names)+1
				for _, name := range names {
					want += "doctor: claude_plugins FAIL plugin " + name + " cannot be checked: its checkout is undecided: " +
						"source clone unresolved (claude.pluginCheckoutRoot unset): " + build.SourceRepoErr.Error() +
						" — repair the path named, or run pfm install --yes from inside your Professor clone to record it again\n"
				}
			}
			var out bytes.Buffer
			tally := &doctorTally{}
			printClaudePluginsDoctor(&out, store, &paths.MapEnv{}, build, retiredPlugins, tally)
			if out.String() != want || tally.warnings != warnings || tally.failures != failures {
				t.Fatalf(
					"got %q tally=%+v\nwant %q warnings=%d failures=%d",
					out.String(),
					tally,
					want,
					warnings,
					failures,
				)
			}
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
	if err := os.MkdirAll(clone, 0o700); err != nil {
		t.Fatal(err)
	}
	// The marker is written the way install records its clone.
	if err := paths.WriteSourceRepoMarker(home, clone); err != nil {
		t.Fatal(err)
	}
	// The marker records the clone's physical path.
	clone, err := filepath.EvalSymlinks(clone)
	if err != nil {
		t.Fatal(err)
	}
	build := doctorClaudePluginBuild(home, pfmconfig.Claude{
		PluginCheckoutRoot: "/opt/plugins", PluginSource: pfmconfig.PluginSourceCheckout, Plugins: plugins,
	})
	if release := doctorClaudePluginBuild(
		home,
		pfmconfig.Claude{PluginSource: pfmconfig.PluginSourceRelease},
	); release.FromCheckout {
		t.Fatalf("claude.pluginSource release: build = %+v, want FromCheckout false", release)
	}
	if !build.FromCheckout || build.Home != home || build.CheckoutRoot != "/opt/plugins" ||
		!reflect.DeepEqual(build.Plugins, plugins) ||
		build.SourceRepo != clone ||
		build.SourceRepoErr != nil {
		t.Fatalf("build = %+v, want source clone %q", build, clone)
	}
}

// TestClaudePluginsDoctorChecksTheCallmeterBinary: an enabled callmeter checkout
// copy runs the binary its wrapper finds at {CALLMETER_HOME}/bin/{plugin.json
// version}/callmeter; on a checkout host doctor fails when the binary install
// placed there is gone, naming the path and the repair.
func TestClaudePluginsDoctorChecksTheCallmeterBinary(t *testing.T) {
	for _, state := range []string{"present", "missing", "not executable"} {
		t.Run(state, func(t *testing.T) {
			home := t.TempDir()
			store := filepath.Join(home, ".claude")
			root := filepath.Join(home, "src")
			callmeterHome := filepath.Join(home, "callmeter-state")
			env := &paths.MapEnv{Values: map[string]string{"CALLMETER_HOME": callmeterHome}}
			for _, dir := range []string{
				filepath.Join(root, "callmeter", "plugins", "callmeter"),
				filepath.Join(home, ".local", "share", "professor-dev", "plugins", "callmeter"),
			} {
				if err := os.MkdirAll(filepath.Join(dir, ".claude-plugin"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(
					filepath.Join(dir, ".claude-plugin", "plugin.json"),
					[]byte(`{"version":"0.3.0"}`),
					0o600,
				); err != nil {
					t.Fatal(err)
				}
			}
			binary := filepath.Join(callmeterHome, "bin", "0.3.0", "callmeter")
			if state != "missing" {
				if err := os.MkdirAll(filepath.Dir(binary), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := testjail.WriteExecutableNeverRun(binary, []byte("#!/bin/sh\n"), 0o700); err != nil {
					t.Fatal(err)
				}
				if state == "not executable" {
					if err := os.Chmod(binary, 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := os.MkdirAll(filepath.Join(store, "plugins"), 0o700); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(map[string]any{"enabledPlugins": map[string]bool{"callmeter@professor": true}})
			if err := os.WriteFile(filepath.Join(store, "settings.json"), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			writeDoctorInstalledPlugins(t, store, "callmeter@professor")
			writeDoctorCache(t, store, "callmeter@professor", "0.3.0", map[string]string{
				filepath.Join(".claude-plugin", "plugin.json"): `{"version":"0.3.0"}`,
			})
			build := installer.ClaudePluginBuild{
				FromCheckout: true, Home: home, CheckoutRoot: root,
				Plugins: []pfmconfig.ClaudePlugin{{ID: "callmeter"}},
			}
			want, failures := "doctor: claude_plugins ok\n", 0
			switch state {
			case "missing":
				want, failures = "doctor: claude_plugins FAIL plugin callmeter@professor binary "+binary+
					" missing: its wrapper would download a release binary, which an unreleased version fails"+
					" — run pfm install --yes\n", 1
			case "not executable":
				want, failures = "doctor: claude_plugins FAIL plugin callmeter@professor binary "+binary+
					" is not an executable file — run pfm install --yes\n", 1
			}
			var out bytes.Buffer
			tally := &doctorTally{}
			printClaudePluginsDoctor(&out, store, env, build, nil, tally)
			if out.String() != want || tally.warnings != 0 || tally.failures != failures {
				t.Fatalf("got %q tally=%+v\nwant %q failures=%d", out.String(), tally, want, failures)
			}
		})
	}
}

func TestEngineSyncHookDoctor(t *testing.T) {
	omitted := "doctor: claude.plugins omits engine-sync — no hook rebuilds the Codex and OpenCode mirrors; " +
		"add engine-sync to claude.plugins\n"
	for _, test := range []struct {
		name     string
		plugins  []pfmconfig.ClaudePlugin
		want     string
		warnings int
	}{
		{"the default list is silent", pfmconfig.DefaultClaudePlugins(), "", 0},
		{"set list without engine-sync warns", []pfmconfig.ClaudePlugin{{ID: "handoff-compaction"}}, omitted, 1},
		{"set empty list warns", nil, omitted, 1},
		{"set list with a lookalike name warns", []pfmconfig.ClaudePlugin{{ID: "engine-sync-extra"}}, omitted, 1},
		{"set list with bare engine-sync is silent", []pfmconfig.ClaudePlugin{{ID: "engine-sync"}}, "", 0},
		{
			"set list with engine-sync@market is silent",
			[]pfmconfig.ClaudePlugin{{ID: "cache-live-control"}, {ID: "engine-sync@market"}},
			"", 0,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			tally := &doctorTally{}
			printEngineSyncHookDoctor(&out, test.plugins, tally)
			if out.String() != test.want || tally.warnings != test.warnings || tally.failures != 0 {
				t.Fatalf(
					"got %q tally=%+v\nwant %q warnings=%d failures=0",
					out.String(),
					tally,
					test.want,
					test.warnings,
				)
			}
		})
	}
}
