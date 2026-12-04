package doctor

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestHerdrReloadRuleDoctor is the plugin-reload row each state of Herdr's
// Claude override prints, its warning count, and the ignore id's silencing.
func TestHerdrReloadRuleDoctor(t *testing.T) {
	const remote = "id = \"claude\"\n\n[[rules]]\nid = \"a\"\nstate = \"idle\"\nregex = ['x']\n"
	built, err := herdr.BuildReloadOverride([]byte(remote))
	if err != nil {
		t.Fatal(err)
	}
	stale, err := herdr.BuildReloadOverride(
		[]byte("id = \"old\"\n\n[[rules]]\nid = \"b\"\nstate = \"idle\"\nregex = ['y']\n"),
	)
	if err != nil {
		t.Fatal(err)
	}
	const hintForeign = " · don't want this? add \"herdr-reload-rule-foreign\" to doctor.ignoreWarnings in {config}\n"
	const hint = " · don't want this? add \"herdr-reload-rule\" to doctor.ignoreWarnings in {config}\n"
	for _, tc := range []struct {
		name       string
		herdr      bool
		remote     string
		override   string
		ignored    bool
		wantOutput string
		wantWarn   int
	}{
		{"no herdr prints nothing", false, remote, "", false, "", 0},
		{"current", true, remote, string(built), false, "herdr: plugin reloads stay silent ({override})\n", 0},
		{
			"missing", true, remote, "", false,
			"herdr: plugin reloads ring Herdr: {override} is missing; run pfm install" + hint, 1,
		},
		{
			"stale", true, remote, string(stale), false,
			"herdr: plugin reloads ring Herdr: {override} is older than Herdr's Claude manifest; run pfm install" + hint, 1,
		},
		{
			"foreign", true, remote, "[[rules]]\nid = \"mine\"\n", false,
			"herdr: {override} is your own override without pfm's plugin-reload rule, so plugin reloads ring Herdr" + hintForeign, 1,
		},
		{
			"unsplicable", true, "id = \"claude\"\n", "", false,
			"herdr: plugin reloads ring Herdr: Herdr's Claude manifest cannot take pfm's rule, so {override} cannot be written: build the Claude override: the remote manifest has no [[rules]] line" + hint, 1,
		},
		{"no remote", true, "", "", false, "herdr: the plugin-reload rule waits for Herdr's Claude manifest\n", 0},
		{
			"ignored", true, remote, "", true,
			"herdr: plugin reloads ring Herdr: {override} is missing; run pfm install IGNORED (doctor.ignoreWarnings)\n", 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			override := filepath.Join(home, "config", "herdr", "agent-detection", "claude.toml")
			write := func(path, content string) {
				if content == "" {
					return
				}
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(home, "state", "herdr", "agent-detection", "remote", "claude.toml"), tc.remote)
			write(override, tc.override)
			runner := &deps.FakeRunner{}
			if tc.herdr {
				runner.ScriptLookPath("herdr", "/opt/herdr/bin/herdr", nil)
			}
			dependencies := Dependencies{Runner: runner, Env: &paths.MapEnv{Values: map[string]string{
				"XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_STATE_HOME": filepath.Join(home, "state"),
			}}}
			filter := warningFilter{ignored: map[warningID]bool{}, configPath: "{config}"}
			if tc.ignored {
				filter.ignored[warnHerdrReloadRule] = true
			}
			var stdout bytes.Buffer
			warnings := printHerdrReloadRuleDoctor(&stdout, dependencies, home, filter)
			if want := strings.NewReplacer("{override}", override).
				Replace(tc.wantOutput); stdout.String() != want ||
				warnings != tc.wantWarn {
				t.Fatalf("output %q warnings %d, want %q and %d", stdout.String(), warnings, want, tc.wantWarn)
			}
		})
	}
}

func TestHerdrReloadRuleDoctorWarnsWhenItCannotCheck(t *testing.T) {
	home := t.TempDir()
	manifest := filepath.Join(home, "state", "herdr", "agent-detection", "remote", "claude.toml")
	if err := os.MkdirAll(manifest, 0o755); err != nil { // a directory where the file belongs: an unreadable manifest
		t.Fatal(err)
	}
	runner := &deps.FakeRunner{}
	runner.ScriptLookPath("herdr", "/opt/herdr/bin/herdr", nil)
	dependencies := Dependencies{Runner: runner, Env: &paths.MapEnv{Values: map[string]string{
		"XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_STATE_HOME": filepath.Join(home, "state"),
	}}}
	var stdout bytes.Buffer
	warnings := printHerdrReloadRuleDoctor(
		&stdout,
		dependencies,
		home,
		warningFilter{ignored: map[warningID]bool{}, configPath: "{config}"},
	)
	want := "herdr: cannot check the plugin-reload rule: read Herdr's Claude manifest " + manifest +
		": read " + manifest + ": is a directory · don't want this? add \"herdr-reload-rule\" to doctor.ignoreWarnings in {config}\n"
	if stdout.String() != want || warnings != 1 {
		t.Fatalf("output %q warnings %d, want %q and 1", stdout.String(), warnings, want)
	}
}
