package installer

import (
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// crosschat's table runs its own binary's server and passes on what a chat's crosschat reads; a family's runs pfm.
func TestCodexServerBodyNamesEachServersOwnCommand(t *testing.T) {
	t.Parallel()
	for name, want := range map[string][]string{
		"chat": {`command = "/h/.local/bin/pfm"`, `args = ["mcp", "serve", "--stdio", "--family", "chat"]`},
		"crosschat": {
			`command = "/h/.local/share/crosschat/bin/crosschat"`, `args = ["mcp", "--engine", "codex"]`,
			`env_vars = ["CROSSCHAT_STATE", "CROSSCHAT_HOME", "XDG_STATE_HOME", "PLUGIN_LOG_DIR", "CODEX_HOME"]`,
		},
	} {
		if got, err := codexServerBody("/h", name); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: body %q, %v; want %q", name, got, err, want)
		}
	}
}

// CROSSCHAT_HOME moves the binary Codex's server and hooks run.
func TestCodexCrosschatFollowsCrosschatHome(t *testing.T) {
	t.Setenv(paths.EnvCrosschatHome, "/moved")
	body, err := codexServerBody("/h", "crosschat")
	if want := `command = "/moved/bin/crosschat"`; err != nil || len(body) == 0 || body[0] != want {
		t.Errorf("server command = %q, %v; want %q", body, err, want)
	}
	hook := codexCrosschatHooks("/h")[0].Command
	if want := "[ ! -x '/moved/bin/crosschat' ] || '/moved/bin/crosschat' hook codex"; hook != want {
		t.Errorf("hook command = %q, want %q", hook, want)
	}
}
