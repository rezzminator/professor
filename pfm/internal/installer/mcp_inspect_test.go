package installer

import (
	"path/filepath"
	"testing"
)

// TestInspectCodexCrosschat: the table is pfm's only in the shape install
// writes, fenced or not; any other is the user's, and a config that does not
// parse is unreadable, never absent.
func TestInspectCodexCrosschat(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "config.toml")
	for _, row := range []struct{ name, config, want, wantErr string }{
		{name: "no file", want: MCPClientAbsent},
		{name: "another server", config: "[mcp_servers.other]\ncommand = \"operator\"\n", want: MCPClientAbsent},
		{name: "install's fence", config: codexCrosschatFence(home), want: MCPClientPFM},
		{name: "install's table without its fence", config: codexCrosschatTable(home), want: MCPClientPFM},
		{
			name: "one key more", config: codexCrosschatTable(home) + "startup_timeout_sec = 30\n",
			want: MCPClientForeignRegistration,
		},
		{
			name: "a hand-written table", config: "[mcp_servers.crosschat]\ncommand = \"operator\"\n",
			want: MCPClientForeignRegistration,
		},
		{
			name: "malformed", config: "broken = [", want: MCPClientUnreadable,
			wantErr: "parse " + path + ": toml: line 1 (last key \"broken\"): unexpected EOF; expected value",
		},
	} {
		if row.config != "" {
			writeFixture(t, path, row.config)
		}
		state, err := InspectCodexCrosschat(path, home)
		detail := ""
		if err != nil {
			detail = err.Error()
		}
		if state != row.want || detail != row.wantErr {
			t.Errorf("%s: state %q error %q, want %q %q", row.name, state, detail, row.want, row.wantErr)
		}
	}
}
