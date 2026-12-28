package installer

import (
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// The table runs crosschat's own binary and passes on what a chat's crosschat reads.
func TestCodexServerBody(t *testing.T) {
	want := []string{
		`command = "/h/.local/share/crosschat/bin/crosschat"`,
		`args = ["mcp", "--engine", "codex"]`,
		`env_vars = ["CROSSCHAT_STATE", "CROSSCHAT_HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "PLUGIN_LOG_DIR", "CODEX_HOME"]`,
	}
	if got, err := codexServerBody("/h"); err != nil || !slices.Equal(got, want) {
		t.Errorf("body %q, %v; want %q", got, err, want)
	}
}

// CROSSCHAT_HOME moves the binary Codex's server and hooks run.
func TestCodexCrosschatFollowsCrosschatHome(t *testing.T) {
	t.Setenv(paths.EnvCrosschatHome, "/moved")
	body, err := codexServerBody("/h")
	if want := `command = "/moved/bin/crosschat"`; err != nil || len(body) == 0 || body[0] != want {
		t.Errorf("server command = %q, %v; want %q", body, err, want)
	}
	hook := codexCrosschatHooks("/h")[0].Command
	if want := "[ ! -x '/moved/bin/crosschat' ] || '/moved/bin/crosschat' hook codex"; hook != want {
		t.Errorf("hook command = %q, want %q", hook, want)
	}
}
