package installer

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// ompHarvesterHost is a host with one omp home and, with enabled, the harvester
// plugin in Claude Code.
func ompHarvesterHost(t *testing.T, enabled bool) (e *engine, output *bytes.Buffer, plugin, home string) {
	t.Helper()
	root := t.TempDir()
	seat := filepath.Join(root, "seat")
	plugin, home = filepath.Join(root, "plugin"), filepath.Join(root, "agent")
	makeDirs(t, home)
	if enabled {
		writeJSONFile(t, filepath.Join(seat, "settings.json"), map[string]any{
			"enabledPlugins": map[string]any{"harvester@professor": true},
		})
		writeJSONFile(t, filepath.Join(seat, "plugins", "installed_plugins.json"), map[string]any{
			"plugins": map[string]any{"harvester@professor": []any{map[string]any{"installPath": plugin}}},
		})
	}
	output = &bytes.Buffer{}
	return &engine{apply: true, options: Options{
		Mode: ModeApply, Home: root, PrimaryConfigDir: seat, OMPHomes: []string{home}, Stdout: output,
	}}, output, plugin, home
}

// The plugin's extension arrives word for word, its agents with pfm's mark; an
// agent the plugin dropped goes, one the user wrote stays through it all.
func TestOMPHarvesterRoundTrip(t *testing.T) {
	t.Parallel()
	e, output, plugin, home := ompHarvesterHost(t, true)
	extension := filepath.Join(home, "extensions", ompHarvesterExtension)
	lead, digger, own := filepath.Join(home, "agents", "rr.md"), filepath.Join(home, "agents", "sub-rr.md"),
		filepath.Join(home, "agents", "rr-mini.md")
	writeFixture(t, filepath.Join(plugin, "omp", "index.ts"), "one\n")
	for _, name := range []string{"rr", "sub-rr", "rr-mini"} {
		writeFixture(t, filepath.Join(plugin, "omp", "agents", name+".md"), "---\nname: "+name+"\n---\nbody\n")
	}
	writeFixture(t, own, "---\nname: rr-mini\n---\nmine\n")

	must(t, e.wireOMPHarvester())
	if got := readFixture(t, extension); got != "one\n" {
		t.Errorf("extension = %q", got)
	}
	want := "---\n# professor: generated from harvester's omp/agents/rr.md by pfm install; edit it there\nname: rr\n---\nbody\n"
	if got := readFixture(t, lead); got != want {
		t.Errorf("rr = %q, want %q", got, want)
	}

	must(t, os.Remove(filepath.Join(plugin, "omp", "agents", "sub-rr.md")))
	output.Reset()
	must(t, e.wireOMPHarvester())
	printed := "  ok      " + extension + "\n  warn    keep " + own + " as it is: pfm did not write it\n  ok      " + lead +
		"\n  change  remove " + digger + "\n"
	if output.String() != printed || pathExists(t, digger) {
		t.Errorf("second install printed %q, want %q", output, printed)
	}

	e.options.Mode = ModeUninstall
	must(t, e.wireOMPHarvester())
	if pathExists(t, extension) || pathExists(t, lead) {
		t.Error("uninstall left harvester's files")
	}
	if got := readFixture(t, own); !strings.HasSuffix(got, "mine\n") {
		t.Errorf("the user's own agent = %q", got)
	}
}

// Files in place stay while the plugin is on its way or older than omp/, and go
// once Claude Code has no harvester.
func TestOMPHarvesterWithoutItsFiles(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		enabled, planned, kept bool
		want                   string
	}{
		"not installed yet":   {planned: true, kept: true, want: "not installed in Claude Code yet"},
		"from before omp":     {enabled: true, kept: true, want: "nothing for omp"},
		"no harvester at all": {want: "change  remove "},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, output, _, home := ompHarvesterHost(t, test.enabled)
			if test.planned {
				e.options.ClaudePlugins = []pfmconfig.ClaudePlugin{{ID: harvesterPlugin}}
			}
			extension := filepath.Join(home, "extensions", ompHarvesterExtension)
			writeFixture(t, extension, "older\n")
			must(t, e.wireOMPHarvester())
			if !strings.Contains(output.String(), test.want) || pathExists(t, extension) != test.kept {
				t.Errorf("printed %q, want %q; extension kept: %t", output, test.want, !test.kept)
			}
		})
	}
}
