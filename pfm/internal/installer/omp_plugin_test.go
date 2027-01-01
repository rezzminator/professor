package installer

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

const (
	ompFixtureIndex = "export default () => {};\n"
	ompFixtureCore  = "export const core = 1;\n"
	ompFixtureRows  = "export const rows = 1;\n"
	ompFixtureNew   = "export const rows = 2;\n"
)

// The predecessor paths are the migration contract, not derived from the production table.
var oldOMPPluginPaths = []string{
	"professor-rules.ts", "professor-handoff.ts", "professor-handoff-0123456789ab/omp/index.ts",
	"professor-agents.ts", "professor-artifacts.ts", "professor-cache.ts", "professor-commands.ts",
	"professor-mouse.ts", "professor-newchat.ts", "professor-plugin.ts", "professor-prompt.ts",
	"professor-reload.ts", "professor-ui.ts", "professor-web.ts", "professor-effort.ts",
}

const oldOMPCrosschat = "// An older crosschat.\n" +
	"// Installed by `pfm install` as {omp home}/extensions/professor-crosschat.ts; edit the\n" +
	"// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.\n" + ompFixtureIndex

func writeOMPPluginSeat(t *testing.T, seat string, installs map[string]string, enabled map[string]bool) {
	t.Helper()
	settings := map[string]bool{}
	for name, on := range enabled {
		settings[name+"@professor"] = on
	}
	records := map[string][]map[string]string{}
	for name, root := range installs {
		records[name+"@professor"] = []map[string]string{{"installPath": root}}
	}
	writeJSONFile(t, filepath.Join(seat, "settings.json"), map[string]any{"enabledPlugins": settings})
	writeJSONFile(t, filepath.Join(seat, "plugins", "installed_plugins.json"), map[string]any{"plugins": records})
}

type ompPluginHost struct {
	*engine
	t          *testing.T
	out        *bytes.Buffer
	installs   map[string]string
	extensions []string
}

func newOMPPluginHost(t *testing.T, homeNames ...string) *ompPluginHost {
	t.Helper()
	root, out := t.TempDir(), new(bytes.Buffer)
	host := &ompPluginHost{
		engine: &engine{apply: true, options: Options{
			Mode: ModeApply, Home: root, PrimaryConfigDir: filepath.Join(root, "seat"), Stdout: out,
		}},
		t: t, out: out, installs: map[string]string{},
	}
	for _, name := range homeNames {
		home := filepath.Join(root, name)
		must(t, os.MkdirAll(home, 0o700))
		host.options.OMPHomes = append(host.options.OMPHomes, home)
		host.extensions = append(host.extensions, filepath.Join(home, "extensions"))
	}
	return host
}

func (host *ompPluginHost) sources(names ...string) {
	host.t.Helper()
	enabled := map[string]bool{}
	for _, name := range names {
		root := filepath.Join(host.options.Home, "installed", name)
		host.installs[name], enabled[name] = root, true
		writeFixture(host.t, filepath.Join(root, "omp", "index.ts"), ompFixtureIndex)
		writeFixture(host.t, filepath.Join(root, "omp", "nested", "rows.ts"), ompFixtureRows)
		writeFixture(host.t, filepath.Join(root, "omp", "notes.md"), "not TypeScript\n")
		writeFixture(host.t, filepath.Join(root, "hooks", "index.ts"), "not omp\n")
		if name == "handoff-compaction" {
			writeFixture(host.t, filepath.Join(root, "core", "part.ts"), ompFixtureCore)
			writeFixture(host.t, filepath.Join(root, "core", "part.mjs"), "not TypeScript\n")
		}
	}
	writeOMPPluginSeat(host.t, host.options.PrimaryConfigDir, host.installs, enabled)
}

func (host *ompPluginHost) wire() (string, error) {
	host.out.Reset()
	err := host.wireOMPPlugins()
	return host.out.String(), err
}

func (host *ompPluginHost) install() string {
	host.t.Helper()
	said, err := host.wire()
	if err != nil {
		host.t.Fatalf("wire omp plugins: %v\n%s", err, said)
	}
	return said
}

func seedOldOMPFiles(t *testing.T, extensions string, paths ...string) {
	t.Helper()
	for _, path := range paths {
		writeFixture(t, filepath.Join(extensions, filepath.FromSlash(path)), "older plugin\n")
	}
}

var ompLoaderExport = regexp.MustCompile(`(?m)^export \* from "\./(professor-[a-z-]+-[0-9a-f]{12})/omp/index\.ts";$`)

func stagedOMPPlugin(t *testing.T, extensions, plugin string) string {
	t.Helper()
	loader := filepath.Join(extensions, "professor-"+plugin+".ts")
	content := readFixture(t, loader)
	match := ompLoaderExport.FindStringSubmatch(content)
	if len(match) == 0 || !strings.HasPrefix(match[1], "professor-"+plugin+"-") ||
		!strings.Contains(content, `export { default } from "./`+match[1]+`/omp/index.ts";`) {
		t.Fatalf("%s is not a loader for %s: %q", loader, plugin, content)
	}
	return filepath.Join(extensions, match[1])
}

func snapshotOMPFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	must(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err == nil {
			out[filepath.ToSlash(name)] = readFixture(t, path)
		}
		return err
	}))
	return out
}

func requireOMPFiles(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	if got := snapshotOMPFiles(t, dir); !maps.Equal(got, want) {
		t.Fatalf("files in %s = %q, want %q", dir, got, want)
	}
}

func TestOMPPluginsMigrateBothHomes(t *testing.T) {
	t.Parallel()
	host := newOMPPluginHost(t, "agent", "other-agent")
	names := []string{"crosschat", "engine-sync", "handoff-compaction", "professor", "thinking-harder"}
	host.sources(names...)
	for _, dir := range host.extensions {
		seedOldOMPFiles(t, dir, oldOMPPluginPaths...)
		seedOldOMPFiles(t, dir, "professor-professor-0123456789ab/omp/index.ts")
		writeFixture(t, filepath.Join(dir, "professor-crosschat.ts"), oldOMPCrosschat)
	}
	host.install()
	for _, dir := range host.extensions {
		for _, name := range names {
			want := map[string]string{"omp/index.ts": ompFixtureIndex, "omp/nested/rows.ts": ompFixtureRows}
			if name == "handoff-compaction" {
				want["core/part.ts"] = ompFixtureCore
			}
			requireOMPFiles(t, stagedOMPPlugin(t, dir, name), want)
		}
		for _, old := range append(oldOMPPluginPaths, "professor-professor-0123456789ab/omp/index.ts") {
			if pathExists(t, filepath.Join(dir, filepath.FromSlash(old))) {
				t.Errorf("the older extension %s still exists in %s", old, dir)
			}
		}
		for _, old := range []string{"professor-handoff-0123456789ab", "professor-professor-0123456789ab"} {
			if pathExists(t, filepath.Join(dir, old)) {
				t.Errorf("the older copy %s still exists in %s", old, dir)
			}
		}
	}
}

func TestOMPPluginsCopyBeforeSwitch(t *testing.T) {
	t.Parallel()
	const plugin = "handoff-compaction"
	host := newOMPPluginHost(t, "agent")
	host.sources(plugin)
	dir := host.extensions[0]
	host.install()
	first := stagedOMPPlugin(t, dir, plugin)
	loader := filepath.Join(dir, "professor-handoff-compaction.ts")
	previous := readFixture(t, loader)
	const older = "professor-handoff.ts"
	seedOldOMPFiles(t, dir, older)
	writeFixture(t, filepath.Join(host.installs[plugin], "omp", "nested", "rows.ts"), ompFixtureNew)

	// The revised copy's last file cannot be written; the loader must still point at the complete old one.
	next := filepath.Join(dir, "professor-handoff-compaction-1476be0607eb")
	blocked := filepath.Join(next, "omp", "nested", "rows.ts")
	must(t, os.MkdirAll(blocked, 0o700))
	if said, err := host.wire(); err == nil || !strings.Contains(err.Error(), "rows.ts") {
		t.Fatalf("writing an incomplete copy returned %v:\n%s", err, said)
	}
	if got := readFixture(t, loader); got != previous {
		t.Fatalf("incomplete copy replaced the old loader with %q", got)
	}
	requireOMPFiles(t, first, map[string]string{
		"core/part.ts": ompFixtureCore, "omp/index.ts": ompFixtureIndex, "omp/nested/rows.ts": ompFixtureRows,
	})
	if got := readFixture(t, filepath.Join(dir, older)); got != "older plugin\n" {
		t.Fatalf("older extension changed before publishing the loader: %q", got)
	}

	// Simulate resuming after the copy reached disk but the loader had not been published.
	must(t, os.Remove(blocked))
	writeFixture(t, blocked, ompFixtureNew)
	said := host.install()
	switchAt, removalAt := strings.Index(said, "rewrite "+loader), strings.Index(said, "remove "+first)
	legacyAt := strings.Index(said, "remove "+filepath.Join(dir, older))
	if switchAt < 0 || removalAt < switchAt || legacyAt < switchAt || strings.Contains(said, "change  stage "+next) {
		t.Fatalf("a complete interrupted copy was not reused before retiring the old one:\n%s", said)
	}
	if got := stagedOMPPlugin(
		t,
		dir,
		plugin,
	); got != next || pathExists(t, first) ||
		pathExists(t, filepath.Join(dir, older)) {
		t.Fatalf("resumed install loaded %s, want only %s", got, next)
	}
	requireOMPFiles(t, next, map[string]string{
		"core/part.ts": ompFixtureCore, "omp/index.ts": ompFixtureIndex, "omp/nested/rows.ts": ompFixtureNew,
	})
}

func TestOMPPluginsIdempotentRepairAndUpdate(t *testing.T) {
	t.Parallel()
	const plugin = "handoff-compaction"
	host := newOMPPluginHost(t, "agent")
	host.sources(plugin)
	dir := host.extensions[0]
	host.install()
	first := stagedOMPPlugin(t, dir, plugin)
	want := snapshotOMPFiles(t, dir)
	if said := host.install(); strings.Contains(said, "  change  ") {
		t.Fatalf("second install changed files:\n%s", said)
	}
	requireOMPFiles(t, dir, want)

	writeFixture(t, filepath.Join(first, "core", "part.ts"), "damaged\n")
	must(t, os.Remove(filepath.Join(first, "omp", "index.ts")))
	host.install()
	requireOMPFiles(t, dir, want)

	writeFixture(t, filepath.Join(host.installs[plugin], "core", "part.ts"), "export const core = 2;\n")
	host.install()
	second := stagedOMPPlugin(t, dir, plugin)
	if second == first || pathExists(t, first) {
		t.Fatalf("changed plugin loaded from %s; old copy %s must go", second, first)
	}
	if got := readFixture(t, filepath.Join(second, "core", "part.ts")); got != "export const core = 2;\n" {
		t.Fatalf("new copy contains %q", got)
	}
}

func TestOMPPluginsKeepOlderReleaseOrPendingInstall(t *testing.T) {
	t.Parallel()
	const plugin = "handoff-compaction"
	for _, tc := range []struct{ name, says string }{
		{"older release", "the installed plugin has nothing for omp; a later version does"},
		{"planned but not installed", "the plugin is not installed in Claude Code yet"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := newOMPPluginHost(t, "agent")
			host.sources(plugin)
			dir := host.extensions[0]
			host.install()
			seedOldOMPFiles(t, dir, "professor-handoff.ts", "professor-handoff-0123456789ab/omp/index.ts")
			want := snapshotOMPFiles(t, dir)
			if tc.name == "older release" {
				must(t, os.Remove(filepath.Join(host.installs[plugin], "omp", "index.ts")))
			} else {
				writeOMPPluginSeat(t, host.options.PrimaryConfigDir, nil, map[string]bool{plugin: true})
				host.options.ClaudePlugins = []pfmconfig.ClaudePlugin{{ID: plugin}}
			}
			if said := host.install(); !strings.Contains(said, tc.says) || strings.Contains(said, "  change  ") {
				t.Fatalf("expected %q and no changes:\n%s", tc.says, said)
			}
			requireOMPFiles(t, dir, want)
		})
	}
}

func TestOMPPluginsRemoveDisabledOrAbsent(t *testing.T) {
	t.Parallel()
	const plugin = "handoff-compaction"
	for _, state := range []string{"disabled", "absent"} {
		t.Run(state, func(t *testing.T) {
			host := newOMPPluginHost(t, "agent")
			host.sources(plugin)
			dir := host.extensions[0]
			host.install()
			current := stagedOMPPlugin(t, dir, plugin)
			seedOldOMPFiles(t, dir, "professor-handoff.ts", "professor-handoff-0123456789ab/omp/index.ts")
			writeFixture(t, filepath.Join(dir, "professor-handoff.json"), "{}\n")
			if state == "disabled" {
				writeOMPPluginSeat(t, host.options.PrimaryConfigDir, host.installs, map[string]bool{plugin: false})
			} else {
				writeOMPPluginSeat(t, host.options.PrimaryConfigDir, nil, nil)
			}
			host.install()
			requireOMPFiles(t, dir, map[string]string{"professor-handoff.json": "{}\n"})
			if pathExists(t, current) || pathExists(t, filepath.Join(dir, "professor-handoff-0123456789ab")) {
				t.Fatal("an obsolete copy folder remains")
			}
		})
	}
}

func TestOMPPluginsUninstallKeepsUnrelatedFiles(t *testing.T) {
	t.Parallel()
	host := newOMPPluginHost(t, "agent")
	host.sources("crosschat", "engine-sync", "handoff-compaction", "professor", "thinking-harder")
	dir := host.extensions[0]
	host.install()
	seedOldOMPFiles(t, dir, oldOMPPluginPaths...)
	want := map[string]string{
		"professor-handoff.json":                           "{}\n",
		"professor-harvester.ts":                           "export default () => {};\n",
		"professor-handoff-mine/omp/index.ts":              "my extension\n",
		"professor-handoff-0123456789ab-mine/omp/index.ts": "my other extension\n",
		"professor-ui-backup.ts":                           "my backup\n",
	}
	for name, data := range want {
		writeFixture(t, filepath.Join(dir, filepath.FromSlash(name)), data)
	}
	// Uninstall works without consulting Claude Code, even if its registry is unreadable.
	writeFixture(t, filepath.Join(host.options.PrimaryConfigDir, "settings.json"), "not json\n")
	host.options.Mode = ModeUninstall
	host.install()
	requireOMPFiles(t, dir, want)
}

func TestOMPPluginsKeepUserLoader(t *testing.T) {
	t.Parallel()
	const plugin = "crosschat"
	host := newOMPPluginHost(t, "agent")
	host.sources(plugin)
	dir := host.extensions[0]
	host.install()
	loader := filepath.Join(dir, "professor-crosschat.ts")
	const own = "export default () => { /* my own extension */ };\n"
	writeFixture(t, loader, own)
	before := snapshotOMPFiles(t, dir)
	writeFixture(t, filepath.Join(host.installs[plugin], "omp", "index.ts"), "export default () => 2;\n")
	if said := host.install(); !strings.Contains(said, "pfm did not write it") {
		t.Fatalf("unexpected result for a user loader:\n%s", said)
	}
	requireOMPFiles(t, dir, before)
	host.options.Mode = ModeUninstall
	host.install()
	requireOMPFiles(t, dir, map[string]string{"professor-crosschat.ts": own})
}

func TestOMPPluginsPreview(t *testing.T) {
	t.Parallel()
	const plugin = "handoff-compaction"
	host := newOMPPluginHost(t, "agent")
	host.sources(plugin)
	dir := host.extensions[0]
	host.install()
	first := stagedOMPPlugin(t, dir, plugin)
	seedOldOMPFiles(t, dir, "professor-handoff.ts")
	before := snapshotOMPFiles(t, dir)
	writeFixture(t, filepath.Join(host.installs[plugin], "omp", "nested", "rows.ts"), ompFixtureNew)
	host.apply = false
	if said := host.install(); !strings.Contains(said, "  change  stage ") ||
		!strings.Contains(said, "  change  rewrite ") || !strings.Contains(said, "  change  remove "+first) {
		t.Fatalf("preview did not plan a switch from %s:\n%s", first, said)
	}
	requireOMPFiles(t, dir, before)
	host.options.Mode = ModeUninstall
	if said := host.install(); !strings.Contains(
		said,
		"  change  remove "+filepath.Join(dir, "professor-handoff-compaction.ts"),
	) {
		t.Fatalf("preview did not plan uninstall:\n%s", said)
	}
	requireOMPFiles(t, dir, before)
}

func TestOMPPluginsNoOMP(t *testing.T) {
	t.Parallel()
	host := newOMPPluginHost(t)
	host.sources("professor")
	writeFixture(t, filepath.Join(host.options.PrimaryConfigDir, "settings.json"), "not json\n")
	if said := host.install(); said != "" {
		t.Fatalf("a host without omp tried to wire extensions:\n%s", said)
	}
}
