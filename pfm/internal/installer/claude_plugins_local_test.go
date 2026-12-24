package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/retired"
)

// writePluginCheckout lays out {root}/{name}/plugins/{name} the way a plugin
// repository does, plus the node_modules, .DS_Store and __pycache__ entries a
// mirror skips.
func writePluginCheckout(t *testing.T, root, name string) string {
	t.Helper()
	plugin := filepath.Join(root, name, "plugins", name)
	writePluginFiles(t, plugin, name)
	writeFixture(t, filepath.Join(plugin, "node_modules", "dep", "index.js"), "module.exports = 1\n")
	writeFixture(t, filepath.Join(plugin, ".DS_Store"), "finder")
	writeFixture(t, filepath.Join(plugin, "hooks", ".DS_Store"), "finder")
	writeFixture(t, filepath.Join(plugin, "hooks", "__pycache__", "run.cpython-312.pyc"), "checkout bytecode")
	return plugin
}

// checkoutVersion is the version writePluginFiles gives every plugin.json.
const checkoutVersion = "9.9.9"

// writePluginFiles writes the files of name's plugin at checkoutVersion into
// dir: what a checkout holds and what Claude snapshots into its cache.
func writePluginFiles(t *testing.T, dir, name string) {
	t.Helper()
	writeFixture(t, filepath.Join(dir, ".claude-plugin", "plugin.json"),
		`{"name":"`+name+`","version":"`+checkoutVersion+`"}`)
	writeFixture(t, filepath.Join(dir, "hooks", "hook.ts"), "export const hook = '"+name+"'\n")
	if err := os.Chmod(filepath.Join(dir, "hooks", "hook.ts"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// pluginTreeFiles maps every regular file under root to its mode and content.
func pluginTreeFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("symlink %s in the copy", path)
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		files[rel] = fmt.Sprintf("%v %s", info.Mode().Perm(), content)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func alphaPluginEngine(
	t *testing.T,
	root string,
) (inst *engine, runner *pluginRunner, out *bytes.Buffer, home, first string) {
	t.Helper()
	home, binary, first, second := pluginFixture(t)
	runner = &pluginRunner{}
	out = &bytes.Buffer{}
	inst = pluginEngine(home, binary, first, second, runner, out, true)
	inst.options.ClaudePluginsFromCheckout = true
	inst.options.ClaudePluginCheckoutRoot = root
	return inst, runner, out, home, first
}

func ownID(name string) string { return name + "@professor" }

func TestClaudePluginTargets(t *testing.T) {
	table := testPlugins
	home := t.TempDir()
	root := t.TempDir()
	for _, p := range table {
		writePluginCheckout(t, root, p.Name)
	}
	partial := t.TempDir()
	writePluginCheckout(t, partial, table[0].Name)
	writePluginCheckout(t, partial, table[2].Name)
	writePluginCheckout(t, partial, table[3].Name)
	writePluginCheckout(t, partial, table[4].Name)
	writePluginCheckout(t, partial, table[5].Name)
	writePluginCheckout(t, partial, table[6].Name)
	// github is a release target; with a fallback, an -alpha one with no
	// checkout, which has no source: one professor marketplace has one source.
	github := func(p testPlugin, fallback string) ClaudePluginTarget {
		target := ClaudePluginTarget{Name: p.Name, ID: p.ID, Source: p.Source, Fallback: fallback, Own: true}
		if fallback != "" {
			target.Source = ""
		}
		return target
	}
	undecided := func(p testPlugin, reason string) ClaudePluginTarget {
		return ClaudePluginTarget{Name: p.Name, ID: p.ID, Undecided: reason, Own: true}
	}
	local := func(p testPlugin, root string) ClaudePluginTarget {
		marketplace := filepath.Join(home, ".local", "share", "professor-dev")
		return ClaudePluginTarget{
			Name: p.Name, ID: p.ID, Source: marketplace,
			Local: true, Marketplace: marketplace, Checkout: filepath.Join(root, p.Name, "plugins", p.Name), Own: true,
		}
	}
	pro := func(targets ...ClaudePluginTarget) []ClaudePluginTarget { return targets }
	installOnly := func(target ClaudePluginTarget) ClaudePluginTarget {
		target.InstallOnly = true
		return target
	}
	defaults := pfmconfig.DefaultClaudePlugins()
	extra := testPlugin{Name: "callmeter", Source: "rezzminator/professor", ID: "callmeter@professor"}
	writePluginCheckout(t, root, extra.Name)
	missing := filepath.Join(
		partial,
		table[1].Name,
		"plugins",
		table[1].Name,
		".claude-plugin",
		"plugin.json",
	)
	// A source clone holds every plugin checkout under its plugins/ directory.
	clone := t.TempDir()
	cloneRoot := filepath.Join(clone, "plugins")
	for _, p := range table {
		writePluginCheckout(t, cloneRoot, p.Name)
	}
	partialClone := t.TempDir()
	for _, index := range []int{0, 2, 3, 4, 5, 6} {
		writePluginCheckout(t, filepath.Join(partialClone, "plugins"), table[index].Name)
	}
	cloneMissing := filepath.Join(
		partialClone, "plugins", table[1].Name, "plugins", table[1].Name, ".claude-plugin", "plugin.json",
	)
	unresolved := errors.New("recorded source repository /gone is not a directory")
	for _, test := range []struct {
		name  string
		build ClaudePluginBuild
		want  []ClaudePluginTarget
	}{
		{"release", ClaudePluginBuild{
			Home: home, CheckoutRoot: root, SourceRepo: clone, Plugins: defaults,
		}, pro(
			github(table[0], ""), github(table[1], ""), github(table[2], ""), github(table[3], ""), github(table[4], ""),
			github(table[5], ""),
			github(table[6], ""),
		)},
		{"checkout source without the key or a source clone", ClaudePluginBuild{
			FromCheckout: true, Home: home, Plugins: defaults,
		}, pro(
			github(table[0], "claude.pluginCheckoutRoot unset and no source clone"),
			github(table[1], "claude.pluginCheckoutRoot unset and no source clone"),
			github(table[2], "claude.pluginCheckoutRoot unset and no source clone"),
			github(table[3], "claude.pluginCheckoutRoot unset and no source clone"),
			github(table[4], "claude.pluginCheckoutRoot unset and no source clone"),
			github(table[5], "claude.pluginCheckoutRoot unset and no source clone"),
			github(table[6], "claude.pluginCheckoutRoot unset and no source clone"),
		)},
		{"checkout source without the key installs from the source clone", ClaudePluginBuild{
			FromCheckout: true, Home: home, SourceRepo: clone, Plugins: defaults,
		}, pro(
			local(table[0], cloneRoot), local(table[1], cloneRoot), local(table[2], cloneRoot), local(table[3], cloneRoot),
			local(table[4], cloneRoot),
			local(table[5], cloneRoot),
			local(table[6], cloneRoot),
		)},
		{"the key wins over the source clone", ClaudePluginBuild{
			FromCheckout: true, Home: home, CheckoutRoot: root, SourceRepo: clone, Plugins: defaults,
		}, pro(
			local(table[0], root), local(table[1], root), local(table[2], root), local(table[3], root),
			local(table[4], root),
			local(table[5], root),
			local(table[6], root),
		)},
		{"a source clone missing a checkout", ClaudePluginBuild{
			FromCheckout: true, Home: home, SourceRepo: partialClone, Plugins: defaults,
		}, pro(
			local(table[0], filepath.Join(partialClone, "plugins")),
			github(table[1], "no checkout at "+cloneMissing+
				" (the source clone's plugins/; claude.pluginCheckoutRoot unset)"),
			local(table[2], filepath.Join(partialClone, "plugins")),
			local(table[3], filepath.Join(partialClone, "plugins")),
			local(table[4], filepath.Join(partialClone, "plugins")),
			local(table[5], filepath.Join(partialClone, "plugins")),
			local(table[6], filepath.Join(partialClone, "plugins")),
		)},
		{"an unresolved source clone leaves the copy undecided", ClaudePluginBuild{
			FromCheckout: true, Home: home, SourceRepoErr: unresolved, Plugins: defaults[:1],
		}, pro(
			undecided(table[0], "source clone unresolved (claude.pluginCheckoutRoot unset): "+unresolved.Error()),
		)},
		{"checkout source with a checkout missing", ClaudePluginBuild{FromCheckout: true, Home: home, CheckoutRoot: partial, Plugins: defaults}, pro(
			local(table[0], partial),
			github(table[1], "no checkout at "+missing+" (claude.pluginCheckoutRoot)"),
			local(table[2], partial),
			local(table[3], partial),
			local(table[4], partial),
			local(table[5], partial),
			local(table[6], partial),
		)},
		{"checkout source with every checkout", ClaudePluginBuild{FromCheckout: true, Home: home, CheckoutRoot: root, Plugins: defaults}, pro(
			local(table[0], root), local(table[1], root), local(table[2], root), local(table[3], root),
			local(table[4], root),
			local(table[5], root),
			local(table[6], root),
		)},
		{"the list decides which bare names", ClaudePluginBuild{
			Home: home, CheckoutRoot: root, Plugins: []pfmconfig.ClaudePlugin{{ID: extra.Name}, {ID: table[2].Name}},
		}, pro(github(extra, ""), github(table[2], ""))},
		{"a bare name beyond the default installs from its checkout", ClaudePluginBuild{
			FromCheckout: true, Home: home, CheckoutRoot: root, Plugins: []pfmconfig.ClaudePlugin{{ID: extra.Name}},
		}, pro(local(extra, root))},
		{"full ids are ensured as named, on any build", ClaudePluginBuild{
			FromCheckout: true, Home: home, CheckoutRoot: root, Plugins: []pfmconfig.ClaudePlugin{
				{ID: "typesafe@typesafe-ai", Source: "typesafe-ai/skills"}, {ID: "thinking-harder@some-market"},
			},
		}, []ClaudePluginTarget{
			{Name: "typesafe", ID: "typesafe@typesafe-ai", Source: "typesafe-ai/skills", MarketplaceName: "typesafe-ai"},
			{Name: "thinking-harder", ID: "thinking-harder@some-market", MarketplaceName: "some-market"},
		}},
		{"a checkout host keeps every unlisted marketplace plugin disabled", ClaudePluginBuild{
			FromCheckout: true, Home: home, CheckoutRoot: root,
			Plugins: []pfmconfig.ClaudePlugin{{ID: table[2].Name}}, Unlisted: []string{extra.Name},
		}, pro(local(table[2], root), installOnly(local(extra, root)))},
		{"a release plans no unlisted plugin", ClaudePluginBuild{
			Home: home, CheckoutRoot: root,
			Plugins: []pfmconfig.ClaudePlugin{{ID: table[2].Name}}, Unlisted: []string{extra.Name},
		}, pro(github(table[2], ""))},
		{"an empty list ensures nothing", ClaudePluginBuild{FromCheckout: true, Home: home, CheckoutRoot: root, Plugins: []pfmconfig.ClaudePlugin{}}, []ClaudePluginTarget{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := ClaudePluginTargets(test.build)
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("targets\n got %+v\nwant %+v", got, test.want)
			}
		})
	}
}

func TestEnsureClaudePluginsFromCheckoutInstallsTheLocalCopy(t *testing.T) {
	root := t.TempDir()
	inst, runner, out, home, first := alphaPluginEngine(t, root)
	simulateClaude(t, runner)
	checkouts := map[string]string{}
	for _, p := range testPlugins {
		checkouts[p.Name] = writePluginCheckout(t, root, p.Name)
	}
	marketplace := filepath.Join(home, ".local", "share", "professor-dev")
	manifestPath := filepath.Join(marketplace, ".claude-plugin", "marketplace.json")
	mirror := func(name string) string { return filepath.Join(marketplace, "plugins", name) }
	// plugin 0: a hand-made marketplace listing it alone, whose plugin dir is a
	// symlink, its manifest carrying a description.
	zero := testPlugins[0].Name
	handManifest := `{"name":"professor","description":"Local install.","owner":{"name":"rezzminator","url":"https://github.com/rezzminator"},` +
		`"plugins":[{"name":"` + zero + `","source":"./plugins/` + zero + `"}]}`
	writeFixture(t, manifestPath, handManifest)
	if err := os.MkdirAll(filepath.Dir(mirror(zero)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(checkouts[zero], mirror(zero)); err != nil {
		t.Fatal(err)
	}
	// plugin 1: a stale copy with a file the checkout no longer has.
	one := testPlugins[1].Name
	writeFixture(t, filepath.Join(mirror(one), ".claude-plugin", "plugin.json"), `{"name":"old"}`)
	writeFixture(t, filepath.Join(mirror(one), "old.txt"), "gone")
	inst.options.Now = func() time.Time { return time.UnixMilli(1766332800123) }
	if err := inst.ensureClaudePlugins(context.Background()); err != nil {
		t.Fatalf("ensureClaudePlugins: %v\n%s", err, out.String())
	}
	// Every refreshed copy reaches the open chats through the professor plugin's reload signal.
	signal := filepath.Join(home, ".local", "state", "professor", "reload.json")
	if got, want := readFixture(t, signal), `{"at":1766332800123,"by":"pfm install"}`+"\n"; got != want {
		t.Fatalf("reload signal %s\n got %q\nwant %q\n%s", signal, got, want, out.String())
	}
	refreshed := make([]string, 0, len(testPlugins))
	for _, p := range testPlugins {
		refreshed = append(refreshed, p.Name)
	}
	if line := "  change  signal open chats to reload plugins (" + strings.Join(refreshed, ", ") +
		" refreshed): write " + signal + "\n"; !strings.Contains(out.String(), line) {
		t.Fatalf("missing %q:\n%s", line, out.String())
	}
	if err := os.Remove(signal); err != nil {
		t.Fatal(err)
	}
	var want []pluginCall
	for _, p := range testPlugins {
		want = append(want,
			pluginCall{"plugin marketplace add " + marketplace, first},
			pluginCall{"plugin install " + ownID(p.Name) + " -y", first},
		)
	}
	if fmt.Sprint(runner.calls) != fmt.Sprint(want) {
		t.Fatalf("calls=%v want %v\n%s", runner.calls, want, out.String())
	}
	wantFiles := map[string]string{}
	for _, p := range testPlugins {
		wantFiles[p.Name] = fmt.Sprint(map[string]string{
			filepath.Join(".claude-plugin", "plugin.json"): "-rw------- " + `{"name":"` + p.Name + `","version":"9.9.9"}`,
			filepath.Join("hooks", "hook.ts"):              "-rwxr-xr-x export const hook = '" + p.Name + "'\n",
		})
		info, err := os.Lstat(mirror(p.Name))
		if err != nil || !info.IsDir() {
			t.Fatalf("%s copy is not a real directory: info=%v err=%v", p.Name, info, err)
		}
		if got := fmt.Sprint(pluginTreeFiles(t, mirror(p.Name))); got != wantFiles[p.Name] {
			t.Fatalf("%s copy\n got %s\nwant %s", p.Name, got, wantFiles[p.Name])
		}
	}
	// The one manifest lists every plugin, each added after the hand-made
	// entry, its description kept.
	var manifest map[string]any
	if err := json.Unmarshal([]byte(readFixture(t, manifestPath)), &manifest); err != nil {
		t.Fatal(err)
	}
	entries := []any{}
	for _, p := range testPlugins {
		entries = append(entries, map[string]any{"name": p.Name, "source": "./plugins/" + p.Name})
	}
	wantManifest := map[string]any{
		"name":        "professor",
		"description": "Local install.",
		"owner":       map[string]any{"name": "rezzminator", "url": "https://github.com/rezzminator"},
		"plugins":     entries,
	}
	if !reflect.DeepEqual(manifest, wantManifest) {
		t.Fatalf("manifest = %v, want %v", manifest, wantManifest)
	}
	for _, line := range []string{
		"  change  replace symlink " + mirror(zero) + " with a copy of " + checkouts[zero] + "\n",
		"  change  refresh " + mirror(one) + " from " + checkouts[one] + "\n",
		"  change  copy " + checkouts[testPlugins[2].Name] + " to " + mirror(testPlugins[2].Name) + "\n",
		"  change  copy " + checkouts[testPlugins[3].Name] + " to " + mirror(testPlugins[3].Name) + "\n",
		"  change  add " + one + " to " + manifestPath + "\n",
	} {
		if !strings.Contains(out.String(), line) {
			t.Fatalf("missing %q:\n%s", line, out.String())
		}
	}
	if strings.Contains(out.String(), "add "+zero+" to "+manifestPath) {
		t.Fatalf("a manifest listing the plugin was rewritten:\n%s", out.String())
	}

	// A second run with every professor id installed and enabled runs nothing
	// and finds every copy current.
	enabled := map[string]any{}
	ids := []string{}
	for _, p := range testPlugins {
		enabled[ownID(p.Name)] = true
		ids = append(ids, ownID(p.Name))
	}
	raw, _ := json.Marshal(map[string]any{"enabledPlugins": enabled})
	writeFixture(t, filepath.Join(first, "settings.json"), string(raw))
	writeInstalledPlugins(t, first, ids...)
	// Finder drops .DS_Store into a copy it shows; the copy still matches.
	writeFixture(t, filepath.Join(mirror(zero), ".DS_Store"), "finder")
	writeFixture(t, filepath.Join(mirror(zero), "hooks", ".DS_Store"), "finder")
	// Python writes its own bytecode cache beside a script a chat runs from the copy.
	writeFixture(t, filepath.Join(mirror(zero), "hooks", "__pycache__", "run.cpython-312.pyc"), "copy bytecode")
	// Claude Code writes typings and a tsconfig.json into a plugin folder it loads.
	writeFixture(
		t,
		filepath.Join(mirror(zero), ".claude-plugin", "types", "claude-code", "index.d.ts"),
		"declare module 'claude-code' {}\n",
	)
	writeFixture(t, filepath.Join(mirror(zero), "tsconfig.json"), `{"extends": "./.claude-plugin/types/tsconfig.json"}`)
	runner.calls = nil
	out.Reset()
	if err := inst.ensureClaudePlugins(context.Background()); err != nil {
		t.Fatalf("second run: %v\n%s", err, out.String())
	}
	if len(runner.calls) != 0 || strings.Contains(out.String(), "change") {
		t.Fatalf("second run changed something: calls=%v\n%s", runner.calls, out.String())
	}
	// Current copies send no reload: no open chat reloads for nothing.
	if _, err := os.Stat(signal); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("second run wrote the reload signal %s: stat err=%v\n%s", signal, err, out.String())
	}
	for _, p := range testPlugins {
		for _, line := range []string{
			"  ok      claude plugin " + p.Name + " copy " + mirror(p.Name) + " matches " + checkouts[p.Name] + "\n",
			"  ok      claude plugin " + ownID(p.Name) + " installed and enabled in " + first + "\n",
		} {
			if !strings.Contains(out.String(), line) {
				t.Fatalf("missing %q:\n%s", line, out.String())
			}
		}
	}
}

// TestEnsureClaudePluginsKeepsAnUnparsableLocalManifest: a local professor
// manifest that does not parse is rewritten whole, its bytes kept as a backup
// the change line names.
func TestEnsureClaudePluginsKeepsAnUnparsableLocalManifest(t *testing.T) {
	root := t.TempDir()
	inst, runner, out, home, _ := alphaPluginEngine(t, root)
	inst.stamp = "fixture"
	simulateClaude(t, runner)
	for _, p := range testPlugins {
		writePluginCheckout(t, root, p.Name)
	}
	manifestPath := filepath.Join(home, ".local", "share", "professor-dev", ".claude-plugin", "marketplace.json")
	broken := `{"name":"professor","description":"hand note",`
	writeFixture(t, manifestPath, broken)
	if err := inst.ensureClaudePlugins(context.Background()); err != nil {
		t.Fatalf("ensureClaudePlugins: %v\n%s", err, out.String())
	}
	backup := manifestPath + ".pre-professor-fixture"
	if got := readFixture(t, backup); got != broken {
		t.Fatalf("backup %s = %q, want %q\n%s", backup, got, broken, out.String())
	}
	line := "  change  add " + testPlugins[0].Name + " to " + manifestPath +
		"; the manifest it replaces kept as " + backup + "\n"
	if !strings.Contains(out.String(), line) {
		t.Fatalf("missing %q:\n%s", line, out.String())
	}
}

// TestEnsureClaudePluginsFromCheckoutWithoutACheckout: on a checkout host each listed plugin
// with a checkout installs as {name}@professor from the professor-dev
// marketplace; one with no checkout installs nothing and fails naming where it
// looked. A release installs every plugin from the GitHub professor
// marketplace and creates no local one.
func TestEnsureClaudePluginsFromCheckoutWithoutACheckout(t *testing.T) {
	// root is claude.pluginCheckoutRoot (withRoot) or the source clone
	// (fromClone, its checkouts under plugins/); with neither, the source clone
	// is the default one under home, which holds no checkout.
	for _, test := range []struct {
		name         string
		fromCheckout bool
		withRoot     bool
		fromClone    bool
		checkouts    []int
		local        []bool
		reason       func(root, home string, p testPlugin) string
		// uninitialised lists the plugins the clone's .gitmodules registers with
		// an empty directory: a submodule never initialised.
		uninitialised []int
		// renamed: each uninitialised plugin replaces one still on the host.
		renamed bool
	}{
		{
			"checkout source without the key or a clone at the default path", true, false, false, nil,
			[]bool{false, false, false, false, false, false, false},
			func(_, home string, p testPlugin) string {
				return "no checkout at " + filepath.Join(home, ".professor", "plugins", p.Name, "plugins", p.Name,
					".claude-plugin", "plugin.json") + " (the source clone's plugins/; claude.pluginCheckoutRoot unset)"
			},
			nil,
			false,
		},
		{
			"checkout source without the key installs from the source clone", true, false, true,
			[]int{0, 1, 2, 3, 4, 5, 6},
			[]bool{true, true, true, true, true, true, true},
			nil,
			nil,
			false,
		},
		{
			"checkout source from the source clone with a submodule never initialised", true, false, true,
			[]int{0, 2, 3, 4, 5, 6},
			[]bool{true, false, true, true, true, true, true},
			func(root, _ string, p testPlugin) string {
				return "submodule plugins/" + p.Name + " is not initialised in " + root +
					": run git submodule update --init plugins/" + p.Name + " there"
			},
			[]int{1},
			false,
		},
		{
			name:         "checkout source from the source clone with a renamed plugin's submodule never initialised",
			fromCheckout: true, fromClone: true, renamed: true,
			checkouts:     []int{0, 2, 3, 4, 5, 6},
			local:         []bool{true, false, true, true, true, true, true},
			uninitialised: []int{1},
		},
		{
			"checkout source with a checkout missing", true, true, false,
			[]int{0, 2, 3, 4, 5, 6},
			[]bool{true, false, true, true, true, true, true},
			func(root, _ string, p testPlugin) string {
				return "no checkout at " + filepath.Join(root, p.Name, "plugins", p.Name, ".claude-plugin", "plugin.json") +
					" (claude.pluginCheckoutRoot)"
			},
			nil,
			false,
		},
		{"release", false, true, false, []int{0, 1, 2, 3, 4, 5, 6}, []bool{false, false, false, false, false, false, false}, nil, nil, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			checkoutRoot := root
			if test.fromClone {
				checkoutRoot = filepath.Join(root, "plugins")
			}
			for _, index := range test.checkouts {
				writePluginCheckout(t, checkoutRoot, testPlugins[index].Name)
			}
			gitmodules := ""
			for _, index := range append(slices.Clone(test.checkouts), test.uninitialised...) {
				name := testPlugins[index].Name
				gitmodules += "[submodule \"" + name + "\"]\n\tpath = plugins/" + name + "\n"
			}
			for _, index := range test.uninitialised {
				if err := os.MkdirAll(filepath.Join(checkoutRoot, testPlugins[index].Name), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if test.uninitialised != nil {
				writeFixture(t, filepath.Join(root, ".gitmodules"), gitmodules)
			}
			configured := root
			if !test.withRoot {
				configured = ""
			}
			inst, runner, out, home, first := alphaPluginEngine(t, configured)
			inst.options.ClaudePluginsFromCheckout = test.fromCheckout
			if test.fromClone {
				inst.options.SourceRepo = root
			}
			if test.renamed {
				successors := map[string][]string{}
				for _, index := range test.uninitialised {
					successors[testPlugins[index].Name] = []string{"former@professor"}
				}
				inst.options.retired = &retired.Lists{ClaudePlugins: successors}
				writeInstalledPlugins(t, first, "former@professor")
			}
			simulateClaude(t, runner)
			err := inst.ensureClaudePlugins(context.Background())
			if test.renamed && err != nil {
				t.Fatalf("ensureClaudePlugins with the former plugin still on the host: %v\n%s", err, out.String())
			}
			var want []pluginCall
			for index, p := range testPlugins {
				switch {
				case test.renamed && slices.Contains(test.uninitialised, index):
					row := "  warn    claude plugin " + p.Name + " is not installed with claude.pluginSource checkout: submodule " +
						"plugins/" + p.Name + " is not initialised in " + root + ": run git submodule update --init plugins/" +
						p.Name + " there — check the plugin out where named, or set claude.pluginCheckoutRoot, then run " +
						"pfm install --yes; until then the plugin it replaces stays"
					if !slices.Contains(strings.Split(out.String(), "\n"), row) {
						t.Fatalf("output lacks the row %q:\n%s", row, out.String())
					}
				case test.local[index]:
					want = append(
						want,
						pluginCall{
							"plugin marketplace add " + filepath.Join(home, ".local", "share", "professor-dev"),
							first,
						},
						pluginCall{"plugin install " + p.ID + " -y", first},
					)
				case test.fromCheckout:
					cause := "claude plugin " + p.ID + " in " + first + ": plugin " + p.Name +
						" is not installed with claude.pluginSource checkout: " + test.reason(root, home, p)
					if err == nil || !strings.Contains(err.Error(), cause) {
						t.Fatalf("%s: err = %v, want %q\n%s", p.Name, err, cause, out.String())
					}
				default:
					want = append(want,
						pluginCall{"plugin marketplace add " + p.Source, first},
						pluginCall{"plugin install " + p.ID + " -y", first},
					)
				}
			}
			if err != nil && (!test.fromCheckout || !slices.Contains(test.local, false)) {
				t.Fatalf("ensureClaudePlugins: %v\n%s", err, out.String())
			}
			if fmt.Sprint(runner.calls) != fmt.Sprint(want) {
				t.Fatalf("calls=%v want %v\n%s", runner.calls, want, out.String())
			}
			if !test.fromCheckout {
				if strings.Contains(out.String(), "not installed") {
					t.Fatalf("release build reported a missing checkout:\n%s", out.String())
				}
				if _, err := os.Stat(filepath.Join(home, ".local", "share")); err == nil {
					t.Fatalf("release build created a local marketplace:\n%s", out.String())
				}
			}
		})
	}
}

// TestOnlyAnUninitialisedSuccessorOfAKeptPluginWaits: either half alone stays
// a target, whose missing checkout fails install.
func TestOnlyAnUninitialisedSuccessorOfAKeptPluginWaits(t *testing.T) {
	t.Parallel()
	targets := []ClaudePluginTarget{
		{Name: "both", Uninitialised: true},
		{Name: "no-predecessor", Uninitialised: true},
		{Name: "plain-missing"},
	}
	rest, waiting := WaitingSuccessors(targets, []KeptRetiredPlugin{{Successor: "both"}, {Successor: "plain-missing"}})
	if !reflect.DeepEqual(waiting, targets[:1]) || !reflect.DeepEqual(rest, targets[1:]) {
		t.Fatalf("waiting = %+v, rest = %+v; want %+v and %+v", waiting, rest, targets[:1], targets[1:])
	}
}

// TestEnsureClaudePluginsUndecidedLeavesEveryID: a checkout host that cannot
// tell where a plugin's checkout is — its source clone moved away, or its
// checkout cannot be read — decides nothing. It leaves the plugin's enabled
// and disabled ids from other marketplaces as they are, runs no plugin command,
// and fails the step naming the error, never acting as if no checkout existed.
func TestEnsureClaudePluginsUndecidedLeavesEveryID(t *testing.T) {
	for _, test := range []struct {
		name   string
		setup  func(t *testing.T, inst *engine, home string)
		reason func(home string, p testPlugin) string
	}{
		{"the recorded source clone moved away", func(t *testing.T, _ *engine, home string) {
			clone := filepath.Join(home, "src", "professor")
			if err := os.MkdirAll(clone, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := paths.WriteSourceRepoMarker(home, clone); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(clone); err != nil {
				t.Fatal(err)
			}
		}, func(string, testPlugin) string { return "source clone unresolved (claude.pluginCheckoutRoot unset)" }},
		{"a checkout that cannot be read", func(t *testing.T, inst *engine, home string) {
			root := filepath.Join(home, "checkouts")
			inst.options.ClaudePluginCheckoutRoot = root
			for _, p := range testPlugins {
				manifest := filepath.Join(writePluginCheckout(t, root, p.Name), ".claude-plugin", "plugin.json")
				if err := os.Remove(manifest); err != nil {
					t.Fatal(err)
				}
				// A manifest that links to itself stats as ELOOP: present, unreadable.
				if err := os.Symlink(manifest, manifest); err != nil {
					t.Fatal(err)
				}
			}
		}, func(string, testPlugin) string { return "checkout unreadable (claude.pluginCheckoutRoot)" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			inst, runner, out, home, first := alphaPluginEngine(t, "")
			test.setup(t, inst, home)
			enabled := map[string]any{}
			ids := []string{}
			dev := func(name string) string { return name + "@" + name + "-dev" }
			for _, p := range testPlugins {
				enabled[p.Name+"@"+p.Name], enabled[dev(p.Name)] = false, true
				ids = append(ids, dev(p.Name))
			}
			raw, err := json.Marshal(map[string]any{
				"enabledPlugins": enabled,
				"pluginConfigs": map[string]any{
					dev(testPlugins[0].Name): map[string]any{"options": map[string]any{"a": 1}},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			settings := filepath.Join(first, "settings.json")
			writeFixture(t, settings, string(raw))
			writeInstalledPlugins(t, first, ids...)
			err = inst.ensureClaudePlugins(context.Background())
			if after := readFixture(t, settings); after != string(raw) {
				t.Fatalf("settings rewritten on an undecided source:\n%s\n%s", after, out.String())
			}
			if len(runner.calls) != 0 {
				t.Fatalf("calls=%v, want none on an undecided source\n%s", runner.calls, out.String())
			}
			for _, p := range testPlugins {
				if err == nil || !strings.Contains(err.Error(), "claude plugin "+p.Name+" in "+first+": ") ||
					!strings.Contains(err.Error(), test.reason(home, p)) {
					t.Fatalf("err = %v, want %s named with %q\n%s", err, p.Name, test.reason(home, p), out.String())
				}
			}
			if strings.Contains(out.String(), "is not installed with claude.pluginSource checkout") {
				t.Fatalf("an undecided source read as a missing checkout:\n%s", out.String())
			}
		})
	}
}

// TestSettingsEditKeepsAWriteMadeAfterItsRead: a chat may write settings.json
// between pfm's read and its rename; pfm re-reads before the rename and
// re-applies its edit to that content, so neither write is lost.
func TestSettingsEditKeepsAWriteMadeAfterItsRead(t *testing.T) {
	const name = "thinking-harder"
	target := &ClaudePluginTarget{Name: name, ID: ownID(name), Own: true}
	installOnly := &ClaudePluginTarget{Name: name, ID: ownID(name), Own: true, InstallOnly: true}
	for _, test := range []struct {
		name     string
		plan     func(string) (string, func() error, error)
		disabled string
	}{
		{"install-only disable", func(path string) (string, func() error, error) {
			return planInstallOnlyDisable(path, installOnly)
		}, ownID(name)},
		{"retired plugin disable", func(path string) (string, func() error, error) {
			return planRetiredPluginDisable(path, target, testRetiredPlugins[name], "fixture")
		}, "old-effort@old-effort"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			writeFixture(t, path, `{"enabledPlugins":{"`+test.disabled+`":true}}`)
			message, edit, err := test.plan(path)
			if err != nil || message == "" {
				t.Fatalf("plan = %q, %v; want an edit", message, err)
			}
			// The chat's write lands after pfm's read.
			writeFixture(t, path, `{"enabledPlugins":{"`+test.disabled+`":true,"chat@chat":true},"theme":"dark"}`)
			if err := edit(); err != nil {
				t.Fatalf("edit: %v", err)
			}
			var got struct {
				EnabledPlugins map[string]bool `json:"enabledPlugins"`
				Theme          string          `json:"theme"`
			}
			if err := json.Unmarshal([]byte(readFixture(t, path)), &got); err != nil {
				t.Fatal(err)
			}
			want := map[string]bool{test.disabled: false, "chat@chat": true}
			if !maps.Equal(got.EnabledPlugins, want) || got.Theme != "dark" {
				t.Fatalf("settings %+v, want enabledPlugins %v and theme dark", got, want)
			}
		})
	}
}

// TestSettingsEditFailsAfterItsRetries: a settings.json that changes again
// before every rename is re-applied settingsEditRetries times, then the edit
// fails naming the file and its repair, leaving the file as the other writer
// left it.
func TestSettingsEditFailsAfterItsRetries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFixture(t, path, `{"enabledPlugins":{"old@old":true}}`)
	rereads, applied := 0, 0
	err := commitSettingsDocument(path, []byte(readFixture(t, path)),
		map[string]any{"enabledPlugins": map[string]any{"old@old": false}},
		func(document map[string]any) error {
			applied++
			document["enabledPlugins"] = map[string]any{"old@old": false}
			return nil
		},
		func(string) ([]byte, error) {
			rereads++
			return fmt.Appendf(nil, `{"enabledPlugins":{"old@old":true},"write":%d}`, rereads), nil
		})
	want := path + " changed under pfm's edit 4 times in a row — rerun pfm install"
	if err == nil || err.Error() != want || rereads != 4 || applied != 3 {
		t.Fatalf("err = %v after %d re-reads and %d re-applies, want %q after 4 and 3", err, rereads, applied, want)
	}
	if got := readFixture(t, path); got != `{"enabledPlugins":{"old@old":true}}` {
		t.Fatalf("settings %q, want the file untouched", got)
	}
}

func TestSettingsEditPreservesDanglingSymlink(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.Symlink("missing.json", path); err != nil {
		t.Fatal(err)
	}
	err := writeSettingsDocument(
		path,
		nil,
		map[string]any{"theme": "dark"},
		func(map[string]any) error { return nil },
	)()
	if err == nil || !strings.Contains(err.Error(), "dangling symlink") {
		t.Fatalf("want actionable dangling symlink error, got %v", err)
	}
	if target, err := os.Readlink(path); err != nil || target != "missing.json" {
		t.Fatalf("settings link changed: %q, %v", target, err)
	}
}
