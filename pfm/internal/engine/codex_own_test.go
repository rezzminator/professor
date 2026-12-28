package engine

import "testing"

// Only a crosschat socket named on the matching flag is a chat's own server.
func TestCodexOwnSocket(t *testing.T) {
	const socket = "unix:///state/codex/crosschat-7.sock"
	for _, test := range []struct {
		name   string
		argv   []string
		socket string
		server bool
	}{
		{"the server", []string{"codex", "app-server", "--listen", socket}, "/state/codex/crosschat-7.sock", true},
		{"its screen", []string{"codex", "--remote", socket}, "/state/codex/crosschat-7.sock", false},
		{"a server told --remote", []string{"codex", "app-server", "--remote", socket}, "", false},
		{"a screen told --listen", []string{"codex", "--listen", socket}, "", false},
		{"another socket name", []string{"codex", "--remote", "unix:///state/codex.sock"}, "", false},
		{"no unix scheme", []string{"codex", "--remote", "/state/crosschat-7.sock"}, "", false},
		{"a flag with no value", []string{"codex", "--remote"}, "", false},
		{"nothing", nil, "", false},
	} {
		if socket, server := CodexOwnSocket(test.argv); socket != test.socket || server != test.server {
			t.Errorf("%s: CodexOwnSocket = %q, %v, want %q, %v", test.name, socket, server, test.socket, test.server)
		}
	}
}
