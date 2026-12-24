package installer

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/retired"
)

// A retired id stays whole while the successor this install plans cannot be
// installed and is not already running; every other retired id goes.
func TestRetireClaudePluginsKeepsForABlockedSuccessor(t *testing.T) {
	const enabledOld = `{"enabledPlugins":{"tinsel@professor":true}}`
	const oldRecord = `"tinsel@professor":[{"scope":"user","installPath":"{store}/plugins/cache/professor/tinsel/1.0"}]`
	const newRecord = `"sparkle@professor":[{"scope":"user","installPath":"{store}/plugins/cache/professor/sparkle/1.0"}]`
	const repair = " — repair that, then run pfm install --yes: it retires this one"
	uninitialised := "submodule plugins/sparkle is not initialised in {clone}: run git submodule update --init " +
		"plugins/sparkle there"
	skip := func(reason string) string {
		return "  skip    claude plugins: retired plugin tinsel@professor kept — its successor sparkle " +
			"cannot be installed: " + reason + repair
	}
	for _, tc := range []struct {
		name, checkout, settings, installs, reason string
		release, unlisted, unplanned, removedToo   bool
		ensured                                    bool
		kept                                       bool
		// doctor is the gap doctor prints before any install step ran.
		doctor *ClaudePluginGap
	}{
		{name: "submodule not initialised", reason: uninitialised, kept: true},
		{
			name: "a disabled old id is kept too", reason: uninitialised, kept: true,
			settings: `{"enabledPlugins":{"tinsel@professor":false}}`,
		},
		{
			name: "checkout unreadable", checkout: "loop", kept: true,
			reason: "its checkout is undecided: checkout unreadable (the source clone's plugins/; " +
				"claude.pluginCheckoutRoot unset): stat {manifest}: too many levels of symbolic links",
		},
		{
			name: "a successor enabled but not installed does not run", reason: uninitialised, kept: true,
			settings: `{"enabledPlugins":{"sparkle@professor":true,"tinsel@professor":true}}`,
		},
		{
			name: "a retired id with no successor goes beside the kept one", reason: uninitialised, kept: true,
			removedToo: true,
		},
		{
			name:     "a successor already running retires the old id",
			settings: `{"enabledPlugins":{"sparkle@professor":true,"tinsel@professor":true}}`,
			installs: `{"version":2,"plugins":{` + oldRecord + `,` + newRecord + `}}`,
		},
		{name: "successor installable", checkout: "present", doctor: &ClaudePluginGap{
			Problem: "plugin tinsel@professor is retired but kept: its successor sparkle is not installed and enabled",
			Fix: "run pfm install --yes: it installs sparkle and retires this one once sparkle runs; " +
				"while sparkle does not run it keeps this one, and what it prints for sparkle says why",
		}},
		{
			name: "the plugin step did not leave the successor running", checkout: "present", ensured: true,
			reason: "this install did not leave it installed and enabled", kept: true,
		},
		{
			name: "the plugin step left the successor running", checkout: "present", ensured: true,
			settings: `{"enabledPlugins":{"sparkle@professor":true,"tinsel@professor":true}}`,
			installs: `{"version":2,"plugins":{` + oldRecord + `,` + newRecord + `}}`,
		},
		{
			name: "a successor installed but disabled does not run", reason: uninitialised, kept: true,
			settings: `{"enabledPlugins":{"sparkle@professor":false,"tinsel@professor":true}}`,
			installs: `{"version":2,"plugins":{` + oldRecord + `,` + newRecord + `}}`,
		},
		{name: "release host", release: true},
		{name: "successor the owner does not plan", unplanned: true},
		{name: "successor only listed by the clone's marketplace", unplanned: true, unlisted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			home, clone := filepath.Join(root, "home"), filepath.Join(root, "clone")
			store := filepath.Join(home, ".claude")
			manifest := filepath.Join(
				clone,
				"plugins",
				"sparkle",
				"plugins",
				"sparkle",
				".claude-plugin",
				"plugin.json",
			)
			fill := strings.NewReplacer("{store}", store, "{clone}", clone, "{manifest}", manifest)
			listed := `{"name":"flights","source":"./plugins/flights"}`
			if tc.unlisted {
				listed += `,{"name":"sparkle","source":"./plugins/sparkle"}`
			}
			writeFixture(t, filepath.Join(clone, ".claude-plugin", "marketplace.json"),
				`{"name":"professor","plugins":[`+listed+`]}`)
			writeFixture(t, filepath.Join(clone, ".gitmodules"), "path = plugins/sparkle\n")
			switch tc.checkout {
			case "present":
				writeFixture(t, manifest, "{}")
			case "loop":
				if err := os.MkdirAll(filepath.Dir(manifest), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(manifest, manifest); err != nil {
					t.Fatal(err)
				}
			}
			settings, installs := tc.settings, tc.installs
			if settings == "" {
				settings = enabledOld
			}
			if installs == "" {
				installs = `{"version":2,"plugins":{` + oldRecord + `}}`
			}
			settingsPath := filepath.Join(store, "settings.json")
			installsPath := filepath.Join(store, "plugins", "installed_plugins.json")
			writeFixture(t, settingsPath, settings)
			writeFixture(t, installsPath, fill.Replace(installs))
			dev := ProfessorDevMarketplace(home)
			devManifest := filepath.Join(dev, ".claude-plugin", "marketplace.json")
			devListing := `{"name":"professor","plugins":[{"name":"tinsel","source":"./plugins/tinsel"}]}`
			writeFixture(t, devManifest, devListing)
			logs := filepath.Join(home, ".local", "state", "pfm", "plugin-logs", "tinsel")
			writeFixture(t, claudeEnvOwnershipPath(ManagedRoot(home)),
				`{"version":1,"files":{},"pluginLogDir":"`+filepath.Dir(logs)+`"}`)
			copies := []string{
				filepath.Join(store, "plugins", "cache", "professor", "tinsel", "1.0", "seed.json"),
				filepath.Join(store, "plugins", "data", "tinsel-professor", "seed.json"),
				filepath.Join(dev, "plugins", "tinsel", "seed.json"),
				filepath.Join(logs, "info.jsonl"),
				filepath.Join(store, "plugins", "cache", "professor", "sparkle", "1.0", "seed.json"),
			}
			for _, path := range copies {
				writeFixture(t, path, "{}")
			}
			lists := &retired.Lists{ClaudePlugins: map[string][]string{"sparkle": {"tinsel@professor"}}}
			if tc.removedToo {
				lists.ClaudePluginsRemoved = []string{"gone@professor"}
				writeFixture(t, filepath.Join(store, "plugins", "data", "gone-professor", "seed.json"), "{}")
			}
			var plugins []pfmconfig.ClaudePlugin
			if !tc.unplanned {
				plugins = []pfmconfig.ClaudePlugin{{ID: "sparkle"}}
			}
			var output bytes.Buffer
			installer := &engine{
				apply:          true,
				pluginsEnsured: tc.ensured,
				managedRoot:    ManagedRoot(home),
				options: Options{
					Mode: ModeApply, Home: home, ConfigDir: store, PrimaryConfigDir: store, SourceRepo: clone,
					Stdout: &output, ClaudePlugins: plugins, ClaudePluginsFromCheckout: !tc.release, retired: lists,
				},
			}
			if tc.doctor != nil {
				build, err := installer.claudePluginBuild()
				if err != nil {
					t.Fatal(err)
				}
				gaps, err := RetiredClaudePluginGaps(
					home, []string{store}, lists.ClaudePluginsRetired(), lists.ClaudePlugins, build,
				)
				if err != nil || len(gaps) != 1 || gaps[0] != *tc.doctor {
					t.Fatalf("doctor gaps = %#v, %v; want %#v", gaps, err, *tc.doctor)
				}
			}
			if err := installer.retireClaudePlugins(); err != nil {
				t.Fatalf("retireClaudePlugins = %v\n%s", err, output.String())
			}
			for _, path := range copies[:4] {
				if _, err := os.Lstat(path); (err == nil) != tc.kept {
					t.Errorf("%s present = %t, want %t (%v)\n%s", path, err == nil, tc.kept, err, output.String())
				}
			}
			if !tc.kept {
				if strings.Contains(output.String(), " kept — ") {
					t.Fatalf("rows name a kept plugin:\n%s", output.String())
				}
				return
			}
			assertRecord(t, settingsPath, settings)
			assertRecord(t, installsPath, fill.Replace(installs))
			assertRecord(t, devManifest, devListing)
			want := fill.Replace(skip(tc.reason))
			if tc.removedToo {
				want += "\n  change  remove " + filepath.Join(store, "plugins", "data", "gone-professor")
			}
			if got := strings.TrimRight(output.String(), "\n"); got != want {
				t.Fatalf("rows:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// A settings file that cannot be read may be the only place the id is enabled.
func TestRetiredPluginOnHostCountsAnUnreadableLocalSettings(t *testing.T) {
	home := t.TempDir()
	store := filepath.Join(home, ".claude")
	if retiredPluginOnHost(home, []string{store}, "tinsel@professor") {
		t.Fatal("an empty store holds tinsel@professor")
	}
	if err := os.MkdirAll(filepath.Join(store, "settings.local.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if !retiredPluginOnHost(home, []string{store}, "tinsel@professor") {
		t.Fatal("an unreadable settings.local.json reads as no trace of tinsel@professor")
	}
}
