package installer

import (
	"bytes"
	"path/filepath"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// One unparseable Codex home costs only itself: every other Codex home is
// still wired.
func TestWireMCPFailingCodexHomeCostsOnlyItself(t *testing.T) {
	home := t.TempDir()
	broken, wired := filepath.Join(home, "codex-broken"), filepath.Join(home, "codex-wired")
	writeFixture(t, filepath.Join(broken, "config.toml"), "broken = [")
	var stdout bytes.Buffer
	e := engine{
		options: Options{
			Home: home, CodexHomes: []string{broken, wired}, Stdout: &stdout,
		},
		apply: true, managedRoot: managedRootForHome(home), stamp: "fixture",
	}
	err := e.wireMCP()
	wantErr := "read Codex MCP config " + filepath.Join(broken, "config.toml") +
		": parse unmanaged Codex MCP config: toml: line 1 (last key \"broken\"): unexpected EOF; expected value"
	if err == nil || err.Error() != wantErr {
		t.Fatalf("wireMCP = %v, want %q", err, wantErr)
	}
	want := codexCrosschatFence(home)
	if got := readFixture(t, filepath.Join(wired, "config.toml")); got != want {
		t.Fatalf("%s was not wired past the failure:\n%s\nwant\n%s", wired, got, want)
	}
}

func TestClaudeUserRegistriesIncludeTheAmbientConfigDirTheLauncherPassesThrough(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	accountDir := pfmconfig.DefaultAccountDir(home, 1)
	accounts := []pfmconfig.Account{{ID: 1, ConfigDir: accountDir}}
	for _, ambient := range []string{accountDir, filepath.Join(home, "ambient")} {
		registries := ClaudeUserRegistries(home, accounts, ambient)
		count := 1
		if ambient != accountDir {
			count = 2
		}
		if len(registries) != count {
			t.Fatalf("registries=%#v, want %d", registries, count)
		}
		wantPath := filepath.Join(accountDir, ".claude.json")
		wantReason := "account 1 (CLAUDE_CONFIG_DIR=" + accountDir + " when pfm spawns it)"
		if registries[0].Path != wantPath || registries[0].Reason != wantReason || registries[0].Account != 1 {
			t.Fatalf("account registry=%#v, want path=%s reason=%q account=1", registries[0], wantPath, wantReason)
		}
		if ambient != accountDir {
			wantReason = "ambient CLAUDE_CONFIG_DIR=" + ambient + " (the claude launcher passes it through — internal_launch.go)"
			if registries[1].Path != filepath.Join(ambient, ".claude.json") || registries[1].Reason != wantReason ||
				registries[1].Account != 0 {
				t.Fatalf("ambient registry=%#v, want dir=%s reason=%q account=0", registries[1], ambient, wantReason)
			}
		}
	}
}
