package doctor

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// TestDoctorReportsCrosschatInEveryCodexHome pins the row of each Codex
// account home's config.toml: install's table is healthy; one missing, written
// by the user, or in a file that does not parse is a warning naming its fix or
// its error, never read as absent.
func TestDoctorReportsCrosschatInEveryCodexHome(t *testing.T) {
	home := filepath.Join(jailTest(t), "home")
	path := filepath.Join(home, ".codex", "config.toml")
	mkdir(t, filepath.Dir(path))
	const row = "doctor: mcp client=codex config={root}/.codex/config.toml crosschat="
	table := "[mcp_servers.crosschat]\ncommand = \"" + home + "/.local/share/crosschat/bin/crosschat\"\n" +
		"args = [\"mcp\", \"--engine\", \"codex\"]\n" +
		"env_vars = [\"CROSSCHAT_STATE\", \"CROSSCHAT_HOME\", \"XDG_STATE_HOME\", \"XDG_CONFIG_HOME\", " +
		"\"PLUGIN_LOG_DIR\", \"CODEX_HOME\"]\n"
	for _, fixture := range []struct {
		name, config, want string
		warnings           int
	}{
		{name: "install's table", config: table, want: row + "pfm\ndoctor: mcp client-cutover=complete\n"},
		{
			name: "absent", config: "model = \"personal\"\n", warnings: 1,
			want: row + "absent remediation=run pfm install --yes\n",
		},
		{
			name: "the user's own", config: "[mcp_servers.crosschat]\ncommand = \"operator\"\n", warnings: 1,
			want: row + "foreign-registration remediation=crosschat in {root}/.codex/config.toml is a user-owned entry " +
				"pfm install will not replace — remove or rename it, then run pfm install --yes\n",
		},
		{
			name: "unreadable", config: "[mcp_servers.crosschat\n", warnings: 1,
			want: row + "unreadable error=parse {root}/.codex/config.toml: toml: line 2: expected '.' or ']' " +
				"to end table name, but got '\\n' instead\n",
		},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			must(t, os.WriteFile(path, []byte(fixture.config), 0o600))
			runtime := pfmconfig.Runtime{}
			runtime.Paths.Home = home
			runtime.Config.CodexAccounts = []pfmconfig.CodexAccount{{ID: 1, Home: filepath.Dir(path)}}
			var stdout bytes.Buffer
			warnings := PrintMCPClientCutover(&stdout, runtime)
			if got := rooted(stdout.String(), home); warnings != fixture.warnings || got != fixture.want {
				t.Errorf("warnings=%d output = %q, want %q", warnings, got, fixture.want)
			}
		})
	}
}
