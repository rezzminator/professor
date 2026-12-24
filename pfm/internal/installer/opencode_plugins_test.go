package installer

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestOpenCodePluginsRoundTrip stages the plugins where OpenCode scans its
// config dir, the dir as written even when the config file is a symlink into a
// dotfiles tree, each carrying this home's pfm binary and its own entry, leaves
// current copies alone, and removes them on uninstall; doctor's probe reports
// each MISSING before the install and after the uninstall, STALE when edited,
// and nothing while current.
func TestOpenCodePluginsRoundTrip(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "opencode", "plugins")
	guard, reporter := filepath.Join(dir, "pfm-engine-guard.js"), filepath.Join(dir, "pfm-herdr.js")
	dotfiles := filepath.Join(home, "dotfiles")
	writeFixture(t, filepath.Join(dotfiles, "opencode.jsonc"), "{}")
	if err := os.MkdirAll(filepath.Dir(OpenCodeConfigPath(home)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dotfiles, "opencode.jsonc"), OpenCodeConfigPath(home)); err != nil {
		t.Fatal(err)
	}
	probe := func(want string) {
		t.Helper()
		var states []string
		for _, row := range probeOpenCodePlugins(home) {
			if filepath.Dir(row.Hook.File) != dir || row.Hook.Target != "opencode" {
				t.Fatalf("probe row %+v, want one naming opencode and a file in %s", row, dir)
			}
			states = append(states, filepath.Base(row.Hook.File)+" "+row.State)
		}
		if got := strings.Join(states, ","); got != want {
			t.Fatalf("probe states=%q, want %q", got, want)
		}
	}
	const missing = "pfm-engine-guard.js missing,pfm-herdr.js missing"
	probe(missing)
	var output bytes.Buffer
	e := &engine{apply: true, options: Options{
		Mode: ModeApply, Home: home, OpenCodeConfigPath: OpenCodeConfigPath(home), Stdout: &output,
	}}
	if err := e.wireOpenCodePlugins(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dotfiles, "plugins")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("plugin staged beside the symlink's target %s: %v", dotfiles, err)
	}
	probe("")
	var raw []byte
	for plugin, wants := range map[string][]string{
		guard: {
			`const ENTRY = ["internal", "engine-guard", "--engine", "opencode"]`,
			`const TOOLS = new Set(["bash", "edit", "write", "apply_patch", "multiedit", "patch"])`,
		},
		reporter: {`const ENTRY = ["internal", "herdr-state", "--engine", "opencode"]`},
	} {
		var err error
		if raw, err = os.ReadFile(plugin); err != nil {
			t.Fatalf("plugin not staged at %s: %v\noutput:\n%s", plugin, err, output.String())
		}
		lines := strings.Split(string(raw), "\n")
		for _, want := range append(wants, `const PFM_BINARY = "`+home+`/.local/bin/pfm"`) {
			if !slices.Contains(lines, want) {
				t.Fatalf("staged plugin %s lacks the line\n%s\ngot:\n%s", plugin, want, raw)
			}
		}
	}
	wantOutput := func(step, verb string) {
		t.Helper()
		if want := verb + guard + "\n" + verb + reporter + "\n"; output.String() != want {
			t.Fatalf("%s output=%q, want %q", step, output.String(), want)
		}
	}
	wantOutput("install", "  change  create ")

	output.Reset()
	if err := e.wireOpenCodePlugins(); err != nil {
		t.Fatal(err)
	}
	wantOutput("second install", "  ok      ")

	writeFixture(t, reporter, readFixture(t, reporter)+"// edited\n")
	probe("pfm-herdr.js stale")

	output.Reset()
	e.options.Mode = ModeUninstall
	if err := e.wireOpenCodePlugins(); err != nil {
		t.Fatal(err)
	}
	wantOutput("uninstall", "  change  remove ")
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Fatalf("uninstall left %v in %s: %v", left, dir, err)
	}
	probe(missing)
}
