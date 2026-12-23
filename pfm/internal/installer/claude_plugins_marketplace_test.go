package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/retired"
)

// TestClaudePluginMarketplaceGaps: a target whose marketplace is registered
// from any source but the one pfm install adds is named; a matching source, an
// unregistered marketplace and a store with no record name nothing.
func TestClaudePluginMarketplaceGaps(t *testing.T) {
	local := ClaudePluginTarget{Name: "p", ID: "p@professor", Source: "/share/professor-dev", Local: true, Own: true}
	github := ClaudePluginTarget{Name: "q", ID: "q@q", Source: "owner/q"}
	sourceless := ClaudePluginTarget{Name: "r", ID: "r@known", MarketplaceName: "known"}
	byURL := ClaudePluginTarget{
		Name: "s", ID: "s@byurl", Source: "https://example.com/byurl.git", MarketplaceName: "byurl",
	}
	pinned := ClaudePluginTarget{Name: "h", ID: "h@h", Source: "owner/h#v1", MarketplaceName: "h"}
	relative := ClaudePluginTarget{Name: "m", ID: "m@mk", Source: "./mk", MarketplaceName: "mk"}
	home := ClaudePluginTarget{Name: "n", ID: "n@mk2", Source: "~/mk2", MarketplaceName: "mk2"}
	targets := []ClaudePluginTarget{local, github, sourceless, byURL, pinned, relative, home}
	repair := "claude plugin marketplace remove "
	for _, test := range []struct {
		name    string
		sources map[string]any
		want    []ClaudePluginGap
	}{
		{"matching", map[string]any{
			"professor": map[string]any{"source": "directory", "path": "/share/professor-dev"},
			"q":         map[string]any{"source": "github", "repo": "owner/q"},
		}, nil},
		{"unregistered", map[string]any{"other": map[string]any{"source": "github", "repo": "x/other"}}, nil},
		{"sourceless full id", map[string]any{
			"known": map[string]any{"source": "github", "repo": "someone/known"},
		}, nil},
		{"matching git url", map[string]any{
			"byurl": map[string]any{"source": "git", "url": "https://example.com/byurl.git"},
		}, nil},
		{"matching url record", map[string]any{
			"byurl": map[string]any{"source": "url", "url": "https://example.com/byurl.git"},
		}, nil},
		{"foreign url record", map[string]any{
			"byurl": map[string]any{"source": "url", "url": "https://example.com/other.git"},
		}, []ClaudePluginGap{{
			"plugin s@byurl marketplace byurl in {file} points at url https://example.com/other.git, " +
				"want https://example.com/byurl.git",
			repair + "byurl, then run pfm install --yes",
		}}},
		{"directory elsewhere", map[string]any{
			"professor": map[string]any{"source": "directory", "path": "/elsewhere/professor-dev"},
		}, []ClaudePluginGap{{
			"plugin p@professor marketplace professor in {file} points at /elsewhere/professor-dev, want /share/professor-dev",
			// pfm install re-points the professor marketplace of ours: no remove.
			"run pfm install --yes",
		}}},
		{"github for a local target", map[string]any{
			"professor": map[string]any{"source": "github", "repo": "rezzminator/professor"},
		}, []ClaudePluginGap{{
			"plugin p@professor marketplace professor in {file} points at rezzminator/professor, want /share/professor-dev",
			"run pfm install --yes",
		}}},
		{"shorthand with a ref", map[string]any{
			"h": map[string]any{"source": "github", "repo": "owner/h"},
		}, nil},
		{"shorthand with a ref elsewhere", map[string]any{
			"h": map[string]any{"source": "github", "repo": "owner/other"},
		}, []ClaudePluginGap{{
			"plugin h@h marketplace h in {file} points at owner/other, want owner/h#v1",
			repair + "h, then run pfm install --yes",
		}}},
		{"directory with a trailing slash", map[string]any{
			"professor": map[string]any{"source": "directory", "path": "/share/professor-dev/"},
		}, nil},
		{"relative and home paths are not compared", map[string]any{
			"mk":  map[string]any{"source": "directory", "path": "/abs/mk"},
			"mk2": map[string]any{"source": "directory", "path": "/abs/mk2"},
		}, nil},
		{"relative path registered from github", map[string]any{
			"mk": map[string]any{"source": "github", "repo": "owner/mk"},
		}, []ClaudePluginGap{{
			"plugin m@mk marketplace mk in {file} points at owner/mk, want ./mk",
			repair + "mk, then run pfm install --yes",
		}}},
		{"github record for a url is not compared", map[string]any{
			"byurl": map[string]any{"source": "github", "repo": "owner/byurl"},
		}, nil},
		{"directory for a url", map[string]any{
			"byurl": map[string]any{"source": "directory", "path": "/abs/byurl"},
		}, []ClaudePluginGap{{
			"plugin s@byurl marketplace byurl in {file} points at /abs/byurl, want https://example.com/byurl.git",
			repair + "byurl, then run pfm install --yes",
		}}},
		{"control characters escaped", map[string]any{
			"byurl": map[string]any{"source": "url", "url": "https://example.com/o\ndoctor: failures=9"},
		}, []ClaudePluginGap{{
			`plugin s@byurl marketplace byurl in {file} points at url https://example.com/o\ndoctor: failures=9, ` +
				"want https://example.com/byurl.git",
			repair + "byurl, then run pfm install --yes",
		}}},
		{"git url", map[string]any{
			"q": map[string]any{"source": "git", "url": "https://example.com/q.git"},
		}, []ClaudePluginGap{{
			"plugin q@q marketplace q in {file} points at git https://example.com/q.git, want owner/q",
			repair + "q, then run pfm install --yes",
		}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := t.TempDir()
			file := filepath.Join(store, "plugins", "known_marketplaces.json")
			known := map[string]any{}
			for name, source := range test.sources {
				known[name] = map[string]any{"source": source}
			}
			raw, _ := json.Marshal(known)
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			gaps, err := ClaudePluginMarketplaceGaps(store, targets)
			for index := range test.want {
				test.want[index].Problem = strings.ReplaceAll(test.want[index].Problem, "{file}", file)
			}
			if err != nil || fmt.Sprint(gaps) != fmt.Sprint(test.want) {
				t.Fatalf("got %v, %v want %v", gaps, err, test.want)
			}
		})
	}
	t.Run("no record", func(t *testing.T) {
		gaps, err := ClaudePluginMarketplaceGaps(t.TempDir(), []ClaudePluginTarget{local, github})
		if err != nil || gaps != nil {
			t.Fatalf("got %v, %v want no gap and no error", gaps, err)
		}
	})
	t.Run("unparsable record", func(t *testing.T) {
		store := t.TempDir()
		file := filepath.Join(store, "plugins", "known_marketplaces.json")
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ClaudePluginMarketplaceGaps(store, []ClaudePluginTarget{local}); err == nil ||
			!strings.Contains(err.Error(), file) {
			t.Fatalf("got %v, want an error naming %s", err, file)
		}
	})
}

// writeMarketplaceClone lays out a source clone: its .claude-plugin/marketplace.json
// listing names in order, and a checkout under plugins/ for each of withCheckout.
func writeMarketplaceClone(t *testing.T, names, withCheckout []string) string {
	t.Helper()
	clone := t.TempDir()
	entries := make([]any, 0, len(names))
	for _, name := range names {
		entries = append(entries, map[string]any{"name": name, "source": "./plugins/" + name + "/plugins/" + name})
	}
	raw, err := json.Marshal(map[string]any{"name": "professor", "plugins": entries})
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(clone, ".claude-plugin", "marketplace.json"), string(raw))
	for _, name := range withCheckout {
		writePluginCheckout(t, filepath.Join(clone, "plugins"), name)
	}
	return clone
}

func bareList(names ...string) []pfmconfig.ClaudePlugin {
	list := make([]pfmconfig.ClaudePlugin, 0, len(names))
	for _, name := range names {
		list = append(list, pfmconfig.ClaudePlugin{ID: name})
	}
	return list
}

// TestClaudePluginBuildWithMarketplacePlugins: a checkout host reads the
// source clone's marketplace: unset claude.plugins becomes every plugin it
// lists, an explicit list stays and the rest are Unlisted; a release and a
// build with no clone are untouched; a list that cannot be read is an error
// beside the unchanged build, never an empty list.
func TestClaudePluginBuildWithMarketplacePlugins(t *testing.T) {
	names := []string{"handoff-compaction", "engine-sync", "callmeter", "thinking-harder", "example-plugin"}
	clone := writeMarketplaceClone(t, names, nil)
	manifest := func(t *testing.T, content string) string {
		dir := t.TempDir()
		writeFixture(t, filepath.Join(dir, ".claude-plugin", "marketplace.json"), content)
		return dir
	}
	defaults := pfmconfig.DefaultClaudePlugins()
	unresolved := errors.New("recorded source repository /gone is not a directory")
	for _, test := range []struct {
		name         string
		build        func(t *testing.T) ClaudePluginBuild
		wantPlugins  []pfmconfig.ClaudePlugin
		wantUnlisted []string
		wantErr      string
	}{
		{"an unset list plans the default list and the rest unlisted", func(*testing.T) ClaudePluginBuild {
			return ClaudePluginBuild{FromCheckout: true, SourceRepo: clone, Plugins: defaults}
		}, defaults, []string{"callmeter", "example-plugin"}, ""},
		{"an explicit list stays and the rest are unlisted", func(*testing.T) ClaudePluginBuild {
			return ClaudePluginBuild{FromCheckout: true, SourceRepo: clone, Plugins: []pfmconfig.ClaudePlugin{
				{ID: "handoff-compaction"}, {ID: "engine-sync@professor"}, {ID: "typesafe@typesafe-ai"},
			}}
		}, []pfmconfig.ClaudePlugin{
			{ID: "handoff-compaction"}, {ID: "engine-sync@professor"}, {ID: "typesafe@typesafe-ai"},
		}, []string{"callmeter", "thinking-harder", "example-plugin"}, ""},
		{"a plugin the clone's retired lists retire is not planned", func(t *testing.T) ClaudePluginBuild {
			shim := writeMarketplaceClone(t, []string{"handoff-compaction", "forward-compaction", "callmeter"}, nil)
			writeFixture(t, filepath.Join(shim, filepath.FromSlash(retired.FileRel)),
				`{"claudePlugins":{"handoff-compaction":["forward-compaction@professor"]}}`)
			return ClaudePluginBuild{FromCheckout: true, SourceRepo: shim, Plugins: bareList("handoff-compaction")}
		}, bareList("handoff-compaction"), []string{"callmeter"}, ""},
		{"a release reads nothing", func(*testing.T) ClaudePluginBuild {
			return ClaudePluginBuild{SourceRepo: clone, Plugins: defaults}
		}, defaults, nil, ""},
		{"no source clone", func(*testing.T) ClaudePluginBuild {
			return ClaudePluginBuild{FromCheckout: true, Plugins: defaults}
		}, defaults, nil, ""},
		{"an explicit list beside a clone without a marketplace", func(t *testing.T) ClaudePluginBuild {
			return ClaudePluginBuild{FromCheckout: true, SourceRepo: t.TempDir(), Plugins: bareList("callmeter")}
		}, bareList("callmeter"), nil, ""},
		{"a default list beside a clone without a marketplace", func(t *testing.T) ClaudePluginBuild {
			return ClaudePluginBuild{FromCheckout: true, SourceRepo: t.TempDir(), Plugins: defaults}
		}, defaults, nil, ""},
		{"an unresolved source clone", func(*testing.T) ClaudePluginBuild {
			return ClaudePluginBuild{FromCheckout: true, SourceRepoErr: unresolved, Plugins: defaults}
		}, defaults, nil, "source clone unresolved: " + unresolved.Error()},
		{"garbage", func(t *testing.T) ClaudePluginBuild {
			return ClaudePluginBuild{FromCheckout: true, SourceRepo: manifest(t, "{"), Plugins: defaults}
		}, defaults, nil, "parse the marketplace plugin list "},
		{"no plugins", func(t *testing.T) ClaudePluginBuild {
			return ClaudePluginBuild{
				FromCheckout: true, SourceRepo: manifest(t, `{"name":"professor","plugins":[]}`), Plugins: defaults,
			}
		}, defaults, nil, "lists no plugins"},
		{"a name that is not a plugin name", func(t *testing.T) ClaudePluginBuild {
			return ClaudePluginBuild{
				FromCheckout: true,
				SourceRepo:   manifest(t, `{"plugins":[{"name":"../x","source":"./x"},{"name":"good","source":"./good"}]}`),
				Plugins:      defaults,
			}
		}, defaults, []string{"good"}, `plugins[0] name "../x" is not a plugin name`},
		{"a name listed twice", func(t *testing.T) ClaudePluginBuild {
			return ClaudePluginBuild{
				FromCheckout: true,
				SourceRepo: manifest(t,
					`{"plugins":[{"name":"a","source":"./a"},{"name":"a","source":"./b"},{"name":"b","source":"./b"}]}`),
				Plugins: defaults,
			}
		}, defaults, []string{"a", "b"}, "lists a twice"},
		{"only bad names", func(t *testing.T) ClaudePluginBuild {
			return ClaudePluginBuild{
				FromCheckout: true, SourceRepo: manifest(t, `{"plugins":[{"name":"../x","source":"./x"}]}`),
				Plugins: defaults,
			}
		}, defaults, nil, `plugins[0] name "../x" is not a plugin name`},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := test.build(t).WithMarketplacePlugins()
			if test.wantErr == "" && err != nil ||
				test.wantErr != "" && (err == nil || !strings.Contains(err.Error(), test.wantErr)) {
				t.Fatalf("err = %v, want %q", err, test.wantErr)
			}
			if !reflect.DeepEqual(got.Plugins, test.wantPlugins) ||
				!reflect.DeepEqual(got.Unlisted, test.wantUnlisted) {
				t.Fatalf(
					"plugins %v unlisted %v, want %v and %v",
					got.Plugins,
					got.Unlisted,
					test.wantPlugins,
					test.wantUnlisted,
				)
			}
		})
	}
}

// simulateClaude plays the claude CLI's own writes for the fake runner in the
// account dir it runs on: an install enables the id in settings.json (through
// its link) and records it installed, a directory marketplace's plugin with a
// snapshot of its copy at its version; a directory marketplace add records the
// marketplace under the name its manifest gives, re-pointing a known one.
func simulateClaude(t *testing.T, runner *pluginRunner) {
	t.Helper()
	readJSON := func(path string) map[string]any {
		document := map[string]any{}
		if raw, err := os.ReadFile(path); err == nil {
			if err := json.Unmarshal(raw, &document); err != nil {
				t.Errorf("simulated claude: parse %s: %v", path, err)
			}
		}
		return document
	}
	writeJSON := func(path string, document map[string]any) {
		raw, err := json.Marshal(document)
		if err != nil {
			t.Errorf("simulated claude: %v", err)
			return
		}
		writeFixture(t, path, string(raw))
	}
	runner.onRun = func(configDir, argv string) {
		fields := strings.Fields(argv)
		switch {
		case len(fields) == 4 && fields[0] == "plugin" && fields[1] == "install":
			settings := filepath.Join(configDir, "settings.json")
			document := readJSON(settings)
			enabled, _ := document["enabledPlugins"].(map[string]any)
			if enabled == nil {
				enabled = map[string]any{}
				document["enabledPlugins"] = enabled
			}
			enabled[fields[2]] = true
			writeJSON(settings, document)
			record := filepath.Join(configDir, "plugins", "installed_plugins.json")
			installed := readJSON(record)
			plugins, _ := installed["plugins"].(map[string]any)
			if plugins == nil {
				plugins = map[string]any{}
				installed["plugins"] = plugins
			}
			installPath := filepath.Join(configDir, "plugins", "cache", fields[2])
			if err := os.MkdirAll(installPath, 0o700); err != nil {
				t.Errorf("simulated claude: %v", err)
			}
			entry := map[string]any{"scope": "user", "installPath": installPath}
			// A directory marketplace's plugin is snapshotted at its plugin.json version.
			name, marketplace, _ := strings.Cut(fields[2], "@")
			known := readJSON(filepath.Join(configDir, "plugins", "known_marketplaces.json"))
			listing, _ := known[marketplace].(map[string]any)
			source, _ := listing["source"].(map[string]any)
			if dir, _ := source["path"].(string); source["source"] == "directory" && dir != "" {
				copyDir := filepath.Join(dir, "plugins", name)
				version, _ := readJSON(filepath.Join(copyDir, ".claude-plugin", "plugin.json"))["version"].(string)
				entry["version"] = version
				if err := mirrorPluginTree(copyDir, installPath); err != nil {
					t.Errorf("simulated claude: %v", err)
				}
			}
			plugins[fields[2]] = []any{entry}
			writeJSON(record, installed)
		case len(fields) == 4 && strings.Join(fields[:3], " ") == "plugin marketplace add" && filepath.IsAbs(fields[3]):
			manifest := readJSON(filepath.Join(fields[3], ".claude-plugin", "marketplace.json"))
			name, _ := manifest["name"].(string)
			path := filepath.Join(configDir, "plugins", "known_marketplaces.json")
			known := readJSON(path)
			known[name] = map[string]any{"source": map[string]any{"source": "directory", "path": fields[3]}}
			writeJSON(path, known)
		}
	}
}

// TestEnsureClaudePluginsFromCheckoutMarketplacePlugins: a checkout-host install puts every
// plugin the source clone's marketplace lists on {name}@professor from the one
// pfm-owned professor-dev marketplace, which lists each checkout copy.
// claude.plugins is the enabled set: a listed plugin is enabled; an unlisted
// one is installed and kept disabled. Unset, the default list is the enabled
// set, exactly as when the key names it. A
// professor marketplace registered from GitHub is re-pointed at the copies,
// never removed, and every option value stays.
func TestEnsureClaudePluginsFromCheckoutMarketplacePlugins(t *testing.T) {
	names := []string{"handoff-compaction", "engine-sync", "callmeter", "thinking-harder"}
	defaultNames := make([]string, 0, len(pfmconfig.DefaultClaudePlugins())+1)
	for _, plugin := range pfmconfig.DefaultClaudePlugins() {
		defaultNames = append(defaultNames, plugin.ID)
	}
	for _, test := range []struct {
		name        string
		names       []string // the marketplace's plugins; nil = names
		list        []pfmconfig.ClaudePlugin
		preview     bool
		wantCalls   func(marketplace string) []string
		wantEnabled map[string]any
	}{
		{
			"claude.plugins is the enabled set", nil, bareList("handoff-compaction", "engine-sync"), false,
			func(marketplace string) []string {
				return []string{
					"plugin marketplace add " + marketplace,
					"plugin marketplace add " + marketplace, "plugin install engine-sync@professor -y",
					"plugin marketplace add " + marketplace, "plugin install thinking-harder@professor -y",
				}
			},
			map[string]any{
				"handoff-compaction@professor": true,
				"engine-sync@professor":        true,
				"callmeter@professor":          false,
				"thinking-harder@professor":    false,
			},
		},
		{
			"unset is the default list and keeps an unlisted plugin disabled",
			append(slices.Clone(defaultNames), "callmeter"), pfmconfig.DefaultClaudePlugins(), false,
			func(marketplace string) []string {
				var calls []string
				for _, name := range defaultNames {
					if name != "handoff-compaction" {
						calls = append(calls, "plugin marketplace add "+marketplace, "plugin install "+name+"@professor -y")
					}
				}
				return calls
			},
			map[string]any{
				"cache-live-control@professor": true,
				"handoff-compaction@professor": true,
				"thinking-harder@professor":    true,
				"god-speed@professor":          true,
				"engine-sync@professor":        true,
				"flights@professor":            true,
				"professor@professor":          true,
				"callmeter@professor":          false,
			},
		},
		// The install enables an install-only plugin and the edit after it disables
		// it: a preview, which cannot read the installed state, names both.
		{"a preview names the disable after an install", nil, bareList("handoff-compaction"), true, nil, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			inst, runner, out, home, first := alphaPluginEngine(t, "")
			inst.apply = !test.preview
			names := names
			if test.names != nil {
				names = test.names
			}
			inst.options.SourceRepo = writeMarketplaceClone(t, names, names)
			inst.options.ClaudePlugins = test.list
			simulateClaude(t, runner)
			marketplace := filepath.Join(home, ".local", "share", "professor-dev")
			// The store's settings.json, linked from the account dir.
			store := filepath.Join(home, ".claude", "settings.json")
			writeFixture(
				t,
				store,
				`{"enabledPlugins":{"handoff-compaction@professor":true,"callmeter@professor":false},`+
					`"pluginConfigs":{"handoff-compaction@professor":{"options":{"ceilingNative":true}},`+
					`"callmeter@professor":{"options":{"x":1}}}}`,
			)
			if err := os.Symlink(store, filepath.Join(first, "settings.json")); err != nil {
				t.Fatal(err)
			}
			writeInstalledPlugins(t, first, "handoff-compaction@professor", "callmeter@professor")
			writeFixture(t, filepath.Join(first, "plugins", "known_marketplaces.json"),
				`{"professor":{"source":{"source":"github","repo":"rezzminator/professor"}}}`)
			if err := inst.ensureClaudePlugins(context.Background()); err != nil {
				t.Fatalf("ensureClaudePlugins: %v\n%s", err, out.String())
			}
			if test.preview {
				for _, name := range []string{"engine-sync", "thinking-harder"} {
					want := "  change  disable " + name + "@professor in "
					if !strings.Contains(out.String(), want) {
						t.Fatalf("preview lacks %q:\n%s", want, out.String())
					}
				}
				return
			}
			if got, want := pluginArgvs(runner), test.wantCalls(marketplace); !reflect.DeepEqual(got, want) {
				t.Fatalf("calls\n got %q\nwant %q\n%s", got, want, out.String())
			}
			var settings map[string]any
			if err := json.Unmarshal([]byte(readFixture(t, store)), &settings); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(settings["enabledPlugins"], test.wantEnabled) {
				t.Fatalf("enabledPlugins = %v, want %v\n%s", settings["enabledPlugins"], test.wantEnabled, out.String())
			}
			wantConfigs := map[string]any{
				"handoff-compaction@professor": map[string]any{"options": map[string]any{"ceilingNative": true}},
				"callmeter@professor":          map[string]any{"options": map[string]any{"x": float64(1)}},
			}
			if !reflect.DeepEqual(settings["pluginConfigs"], wantConfigs) {
				t.Fatalf("pluginConfigs = %v, want %v", settings["pluginConfigs"], wantConfigs)
			}
			gaps, err := ClaudePluginMarketplaceGaps(first, ClaudePluginTargets(ClaudePluginBuild{
				FromCheckout: true, Home: home, SourceRepo: inst.options.SourceRepo, Plugins: bareList(names...),
			}))
			if err != nil || len(gaps) != 0 {
				t.Fatalf("marketplaces left foreign: %v %v", gaps, err)
			}
			var manifest claudeplugin.Marketplace
			if err := json.Unmarshal([]byte(readFixture(t,
				filepath.Join(marketplace, ".claude-plugin", "marketplace.json"))), &manifest); err != nil {
				t.Fatal(err)
			}
			if manifest.Name != "professor" || len(manifest.Plugins) != len(names) {
				t.Fatalf("manifest = %+v, want professor listing %v", manifest, names)
			}
			for _, name := range names {
				if got := pluginTreeFiles(t, filepath.Join(marketplace, "plugins", name)); len(got) != 2 {
					t.Fatalf("%s copy = %v, want the checkout's two files", name, got)
				}
			}
			lines := []string{
				"  ok      claude plugin callmeter@professor installed in " + first + ", kept disabled: claude.plugins does not list callmeter\n",
			}
			if test.names == nil {
				lines = append(
					lines,
					"  change  disable thinking-harder@professor in "+filepath.Join(first, "settings.json")+
						": claude.plugins does not list thinking-harder\n",
				)
			}
			for _, line := range lines {
				if !strings.Contains(out.String(), line) {
					t.Fatalf("missing %q:\n%s", line, out.String())
				}
			}
		})
	}
}

// TestEnsureClaudePluginsFailsAListedPluginLeftOff: a checkout-host install fails a
// plugin claude.plugins lists that has no checkout, and after an applied one a
// listed plugin not installed from its checkout copy and enabled, each a FAIL
// naming the plugin, the account dir and each cause, never a quiet skip. A dry
// run and a plugin left right fail nothing.
func TestEnsureClaudePluginsFailsAListedPluginLeftOff(t *testing.T) {
	const name = "handoff-compaction"
	dev := ownID(name)
	for _, test := range []struct {
		name      string
		checkout  bool
		simulate  bool
		apply     bool
		wantCause []string
	}{
		{"its checkout is missing", false, true, true, []string{
			"plugin " + name + " is not installed with claude.pluginSource checkout: no checkout at ",
		}},
		{"the install left it disabled", true, false, true, []string{
			"not installed from its checkout copy and enabled after this install: ",
			"plugin " + dev + " not installed in {first}", "plugin " + dev + " not enabled in {first}/settings.json",
		}},
		{"a dry run", true, false, false, nil},
		{"installed and enabled", true, true, true, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			home, binary, first, second := pluginFixture(t)
			runner := &pluginRunner{}
			var out bytes.Buffer
			inst := pluginEngine(home, binary, first, second, runner, &out, test.apply)
			inst.options.ClaudePluginsFromCheckout = true
			inst.options.ClaudePlugins = bareList(name)
			var checkouts []string
			if test.checkout {
				checkouts = []string{name}
			}
			inst.options.SourceRepo = writeMarketplaceClone(t, []string{name}, checkouts)
			if test.simulate {
				simulateClaude(t, runner)
			}
			err := inst.ensureClaudePlugins(context.Background())
			if test.wantCause == nil {
				if err != nil || strings.Contains(out.String(), "FAIL") {
					t.Fatalf("err = %v, want none\n%s", err, out.String())
				}
				return
			}
			prefix := "  FAIL    claude plugin " + dev + " in " + first + ": "
			line := ""
			for _, candidate := range strings.Split(out.String(), "\n") {
				if strings.HasPrefix(candidate, prefix) {
					line = candidate
				}
			}
			if err == nil || line == "" || !strings.Contains(err.Error(), strings.TrimPrefix(line, "  FAIL    ")) {
				t.Fatalf("err = %v, want the FAIL line %q…\n%s", err, prefix, out.String())
			}
			for _, cause := range test.wantCause {
				cause = strings.NewReplacer("{first}", first, "{second}", second).Replace(cause)
				if !strings.Contains(line, cause) {
					t.Fatalf("FAIL line %q lacks %q", line, cause)
				}
			}
		})
	}
}

// TestEnsureClaudePluginsFromCheckoutUnlistedPluginLeftEnabled: an unlisted
// marketplace plugin found enabled is disabled; one with no checkout is never
// installed from GitHub while its enabled id is still disabled, and a
// professor marketplace the add does not re-point is a failure naming what the
// remove would delete, never reported ensured.
func TestEnsureClaudePluginsFromCheckoutUnlistedPluginLeftEnabled(t *testing.T) {
	for _, test := range []struct {
		name       string
		foreign    bool
		noCheckout bool
		want       []string
		wantErr    string
	}{
		{"an enabled unlisted plugin is disabled", false, false, []string{
			"  ok      claude plugin callmeter@professor installed in {first}\n",
			"  change  disable callmeter@professor in {first}/settings.json: claude.plugins does not list callmeter\n",
		}, ""},
		{"no checkout: never installed from GitHub, its copy still disabled", false, true, []string{
			"  skip    claude plugin callmeter: not installed — claude.plugins does not list it and claude.pluginSource checkout finds no checkout of it: no checkout at ",
			"disable callmeter@professor in {first}/settings.json",
		}, ""},
		{
			"a re-point that does not take", true, false, nil,
			"claude plugin callmeter@professor in {first}: plugin callmeter@professor marketplace professor in " +
				"{first}/plugins/known_marketplaces.json points at /elsewhere/professor-dev, want {home}/.local/share/professor-dev" +
				" after the add — claude plugin marketplace remove professor deletes the saved options and data of its plugins",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			home, binary, first, second := pluginFixture(t)
			runner := &pluginRunner{}
			var out bytes.Buffer
			inst := pluginEngine(home, binary, first, second, runner, &out, true)
			inst.options.ClaudePluginsFromCheckout = true
			names := []string{"handoff-compaction", "callmeter"}
			withCheckout := names
			if test.noCheckout {
				withCheckout = names[:1]
			}
			inst.options.SourceRepo = writeMarketplaceClone(t, names, withCheckout)
			inst.options.ClaudePlugins = bareList("handoff-compaction")
			writeFixture(t, filepath.Join(first, "settings.json"),
				`{"enabledPlugins":{"handoff-compaction@professor":true,"callmeter@professor":true}}`)
			installed := []string{"handoff-compaction@professor", "callmeter@professor"}
			if test.noCheckout {
				// Never installed: with no checkout there is no copy to install.
				installed = installed[:1]
			}
			writeInstalledPlugins(t, first, installed...)
			professor := filepath.Join(home, ".local", "share", "professor-dev")
			if test.foreign {
				professor = "/elsewhere/professor-dev"
			}
			known, err := json.Marshal(map[string]any{
				"professor": map[string]any{"source": map[string]any{"source": "directory", "path": professor}},
			})
			if err != nil {
				t.Fatal(err)
			}
			writeFixture(t, filepath.Join(first, "plugins", "known_marketplaces.json"), string(known))
			err = inst.ensureClaudePlugins(context.Background())
			replace := strings.NewReplacer("{first}", first, "{second}", second, "{home}", home)
			if want := replace.Replace(test.wantErr); want == "" && err != nil ||
				want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
				t.Fatalf("err = %v, want %q\n%s", err, want, out.String())
			}
			for _, line := range test.want {
				if line = replace.Replace(line); !strings.Contains(out.String(), line) {
					t.Fatalf("missing %q:\n%s", line, out.String())
				}
			}
			for _, call := range runner.calls {
				if strings.Contains(call.argv, "rezzminator/professor") ||
					strings.Contains(call.argv, "install callmeter@") {
					t.Fatalf("unlisted callmeter installed: %q\n%s", call.argv, out.String())
				}
			}
			if test.foreign && strings.Contains(out.String(), "  ok      claude plugin callmeter@professor") {
				t.Fatalf("callmeter reported ensured while its marketplace points elsewhere:\n%s", out.String())
			}
			if strings.Contains(out.String(), "kept disabled") {
				t.Fatalf("callmeter reported kept disabled while enabled:\n%s", out.String())
			}
		})
	}
}

// TestEnsureClaudePluginsRefreshesAKnownProfessorMarketplace: a release build
// installing a plugin of ours from GitHub first refreshes the professor
// marketplace Claude Code already knows, once per pass; a failed refresh is a
// warning, and the install that then fails names the refresh as its repair,
// not the claude.plugins entry; a disabled install record of any older
// version is brought current before the install enables it, and an update
// that fails leaves it disabled.
func TestEnsureClaudePluginsRefreshesAKnownProfessorMarketplace(t *testing.T) {
	notListed := `plugin "thinking-harder" not found in marketplace "professor"`
	for _, test := range []struct {
		name     string
		plugins  []pfmconfig.ClaudePlugin
		disabled string
		fail     []string
		want     []string
		err      func(first, binary string) string
		line     func(first, binary string) string
	}{
		{
			name:    "refreshed once for every install",
			plugins: []pfmconfig.ClaudePlugin{{ID: "thinking-harder"}, {ID: "engine-sync"}},
			want: []string{
				"plugin marketplace update professor",
				"plugin marketplace add rezzminator/professor",
				"plugin install thinking-harder@professor -y",
				"plugin marketplace add rezzminator/professor",
				"plugin install engine-sync@professor -y",
			},
			err: func(string, string) string { return "" },
			line: func(first, binary string) string {
				return "  change  run CLAUDE_CONFIG_DIR=" + first + " " + binary + " plugin marketplace update professor:" +
					" Claude Code's listing of marketplace professor may predate this release"
			},
		},
		{
			name:    "a failed refresh is the failed install's repair",
			plugins: []pfmconfig.ClaudePlugin{{ID: "thinking-harder"}},
			fail:    []string{"plugin marketplace update professor", "plugin install thinking-harder@professor -y"},
			want: []string{
				"plugin marketplace update professor",
				"plugin marketplace add rezzminator/professor",
				"plugin install thinking-harder@professor -y",
			},
			err: func(first, binary string) string {
				return "claude plugin thinking-harder@professor in " + first + ": plugin install thinking-harder@professor -y: exit 1" +
					` stderr="` + strings.ReplaceAll(notListed, `"`, `\"`) + `" — Claude Code's listing of marketplace` +
					" professor may predate thinking-harder and could not be refreshed: run CLAUDE_CONFIG_DIR=" + first + " " +
					binary + " plugin marketplace update professor, then pfm install --yes"
			},
			line: func(first, _ string) string {
				return "  warn    claude plugin marketplace professor in " + first + " not refreshed:" +
					` plugin marketplace update professor: exit 1 stderr="` + strings.ReplaceAll(notListed, `"`, `\"`) + `"`
			},
		},
		{
			name:     "a disabled old record is brought current before it is enabled",
			plugins:  []pfmconfig.ClaudePlugin{{ID: "thinking-harder"}},
			disabled: "0.9.0",
			want: []string{
				"plugin marketplace update professor",
				"plugin update thinking-harder@professor --scope user -y",
				"plugin marketplace add rezzminator/professor",
				"plugin install thinking-harder@professor -y",
			},
			err: func(string, string) string { return "" },
			line: func(first, binary string) string {
				return "  change  run CLAUDE_CONFIG_DIR=" + first + " " + binary +
					" plugin update thinking-harder@professor --scope user -y: plugin thinking-harder@professor is disabled at" +
					" version 0.9.0, brought to its marketplace's current version before it is enabled"
			},
		},
		{
			name:     "a failed update leaves the old record disabled",
			plugins:  []pfmconfig.ClaudePlugin{{ID: "thinking-harder"}},
			disabled: "0.9.0",
			fail:     []string{"plugin update thinking-harder@professor --scope user -y"},
			want: []string{
				"plugin marketplace update professor",
				"plugin update thinking-harder@professor --scope user -y",
			},
			err: func(first, _ string) string {
				return "claude plugin thinking-harder@professor in " + first +
					": plugin update thinking-harder@professor --scope user -y: exit 1" +
					` stderr="` + strings.ReplaceAll(notListed, `"`, `\"`) + `"`
			},
			line: func(string, string) string { return "" },
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			home, binary, first, second := pluginFixture(t)
			writeKnownMarketplaces(t, first, pfmconfig.ProfessorMarketplace)
			if test.disabled != "" {
				writeFixture(t, filepath.Join(first, "settings.json"),
					`{"enabledPlugins":{"thinking-harder@professor":false}}`)
				installPath := filepath.Join(first, "plugins", "cache", "professor", "thinking-harder", test.disabled)
				if err := os.MkdirAll(installPath, 0o700); err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal(map[string]any{"version": 2, "plugins": map[string]any{
					"thinking-harder@professor": []any{
						map[string]any{"scope": "user", "installPath": installPath, "version": test.disabled},
					},
				}})
				if err != nil {
					t.Fatal(err)
				}
				writeFixture(t, filepath.Join(first, "plugins", "installed_plugins.json"), string(raw))
			}
			runner := &pluginRunner{fail: map[string]string{}}
			for _, argv := range test.fail {
				runner.fail[first+" "+argv] = notListed
			}
			var out bytes.Buffer
			inst := pluginEngine(home, binary, first, second, runner, &out, true)
			inst.options.ClaudePlugins = test.plugins
			err := inst.ensureClaudePlugins(context.Background())
			got := ""
			if err != nil {
				got = err.Error()
			}
			if want := test.err(first, binary); got != want {
				t.Fatalf("error\n got %s\nwant %s\n%s", got, want, out.String())
			}
			if argvs := pluginArgvs(runner); !reflect.DeepEqual(argvs, test.want) {
				t.Fatalf("commands\n got %q\nwant %q\n%s", argvs, test.want, out.String())
			}
			line := test.line(first, binary)
			if line != "" && !slices.Contains(strings.Split(out.String(), "\n"), line) {
				t.Fatalf("output lacks the line\n%s\ngot:\n%s", line, out.String())
			}
		})
	}
}
