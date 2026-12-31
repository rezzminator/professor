package installer

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// The extension follows the plugin Claude Code runs: it arrives and is renewed word for word, stays while the plugin
// is on its way or older than omp/, and goes with the plugin or on uninstall.
func TestOMPProfessorPlugin(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	seat, plugin, home := filepath.Join(root, "seat"), filepath.Join(root, "plugin"), filepath.Join(root, "agent")
	source, extension := filepath.Join(
		plugin,
		"omp",
		"index.ts",
	), filepath.Join(
		home,
		"extensions",
		ompProfessorExtension,
	)
	makeDirs(t, home)
	enable := func(on bool) {
		writeJSONFile(t, filepath.Join(seat, "settings.json"), map[string]any{
			"enabledPlugins": map[string]any{"professor@professor": on},
		})
	}
	writeJSONFile(t, filepath.Join(seat, "plugins", "installed_plugins.json"), map[string]any{
		"plugins": map[string]any{"professor@professor": []any{map[string]any{"installPath": plugin}}},
	})
	var output bytes.Buffer
	e := &engine{apply: true, options: Options{
		Mode: ModeApply, Home: root, PrimaryConfigDir: seat, OMPHomes: []string{home}, Stdout: &output,
	}}
	wire := func(step, printed, want string) {
		t.Helper()
		output.Reset()
		must(t, e.wireOMPProfessor())
		got := ""
		if pathExists(t, extension) {
			got = readFixture(t, extension)
		}
		if !strings.Contains(output.String(), printed) || got != want {
			t.Errorf("%s: printed %q, want %q; extension %q, want %q", step, output.String(), printed, got, want)
		}
	}

	enable(true)
	writeFixture(t, source, "one\n")
	wire("install", "change", "one\n")
	wire("again", "ok      "+extension, "one\n")
	writeFixture(t, source, "two\n")
	wire("a newer plugin", "change", "two\n")
	must(t, os.Remove(source))
	wire("a plugin from before omp/", "nothing for omp", "two\n")
	writeFixture(t, source, "two\n")

	enable(false)
	e.options.ClaudePlugins = []pfmconfig.ClaudePlugin{{ID: professorPlugin}}
	wire("planned, not installed", "not installed in Claude Code yet", "two\n")
	e.options.ClaudePlugins = nil
	wire("no plugin", "change  remove "+extension, "")

	enable(true)
	wire("back", "change", "two\n")
	e.options.Mode = ModeUninstall
	wire("uninstall", "change  remove "+extension, "")
}
