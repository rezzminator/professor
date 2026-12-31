package doctor

import (
	"bytes"
	"errors"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// The claude.statusLine row: unset prints nothing; a set command whose first word resolves (a home
// prefix expanded the way the shell does) is an uncounted ok row naming the command it runs instead
// of pfm's own; one that does not resolve is one counted warning naming the key, the value and the fix.
func TestClaudeStatusLineDoctor(t *testing.T) {
	const home, configPath = "/srv/owner", "/cfg/pfm.config.json"
	notFound := errors.New(`exec: "x": executable file not found in $PATH`)
	for _, test := range []struct {
		name, command, path string
		lookup              string
		lookupErr           error
		want                string
		warnings            int
	}{
		{name: "unset prints nothing"},
		{name: "pfm's own old script prints nothing", command: "~/.local/bin/pfm-statusline", path: configPath},
		{
			name: "home-relative command resolves", command: "~/.local/bin/quota-statusline --rows 2", path: configPath,
			lookup: "/srv/owner/.local/bin/quota-statusline",
			want: "doctor: config claude.statusLine=~/.local/bin/quota-statusline --rows 2 (file) ok — the Claude " +
				"status line runs this command (/srv/owner/.local/bin/quota-statusline), not /srv/owner/.local/bin/pfm internal statusline\n",
		},
		{
			name: "$HOME prefix expands", command: "$HOME/bin/status", path: configPath, lookup: "/srv/owner/bin/status",
			want: "doctor: config claude.statusLine=$HOME/bin/status (file) ok — the Claude status line runs this " +
				"command (/srv/owner/bin/status), not /srv/owner/.local/bin/pfm internal statusline\n",
		},
		{
			name: "bare name on PATH", command: "status-row", path: configPath, lookup: "status-row",
			want: "doctor: config claude.statusLine=status-row (file) ok — the Claude status line runs this command " +
				"(/usr/bin/status-row), not /srv/owner/.local/bin/pfm internal statusline\n",
		},
		{
			name: "unresolved names key, value and fix", command: "${HOME}/bin/gone -x", path: configPath,
			lookup: "/srv/owner/bin/gone", lookupErr: notFound, warnings: 1,
			want: "doctor: config claude.statusLine=${HOME}/bin/gone -x (file) UNRESOLVED: /srv/owner/bin/gone is not " +
				"an executable (" + notFound.Error() + ") — fix: point claude.statusLine in /cfg/pfm.config.json at an " +
				"executable command, or remove it to run /srv/owner/.local/bin/pfm internal statusline\n",
		},
		{
			name: "unresolved with no config path", command: "gone", lookup: "gone", lookupErr: notFound, warnings: 1,
			want: "doctor: config claude.statusLine=gone (file) UNRESOLVED: gone is not an executable (" +
				notFound.Error() + ") — fix: point claude.statusLine in the machine config at an executable command, " +
				"or remove it to run /srv/owner/.local/bin/pfm internal statusline\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			runner := &deps.FakeRunner{}
			if test.lookup != "" {
				resolved := test.lookup
				if test.lookup == "status-row" {
					resolved = "/usr/bin/status-row"
				}
				if test.lookupErr != nil {
					resolved = ""
				}
				runner.ScriptLookPath(test.lookup, resolved, test.lookupErr)
			}
			machine := config.Config{Path: test.path, Claude: config.ClaudePrefs{StatusLine: test.command}}
			if test.command != "" {
				machine.Sources = map[string]config.Source{config.KeyClaudeStatusLine: config.SourceFile}
			}
			var out bytes.Buffer
			warnings := printClaudeStatusLineDoctor(
				&out, config.Runtime{Config: machine, Paths: paths.Values{Home: home}}, runner,
			)
			if out.String() != test.want || warnings != test.warnings {
				t.Fatalf(
					"printed %q counting %d, want %q counting %d",
					out.String(),
					warnings,
					test.want,
					test.warnings,
				)
			}
		})
	}
}
