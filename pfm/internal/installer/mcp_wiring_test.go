package installer

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

func TestMCPWireFailureStillEnablesTheUnits(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	codexHome := filepath.Join(home, ".codex")
	codexConfig := filepath.Join(codexHome, "config.toml")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "absent.toml"), codexConfig); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{manager: true}
	installer := engine{
		options: Options{
			scheduler: schedulerFor(servicemanager.KindSystemd),
			Mode:      ModeApply, Home: home, ConfigDir: filepath.Join(home, ".claude"),
			CodexHomes: []string{codexHome},
			ConfigPath: testConfigPath(t), Runner: runner, Stdout: io.Discard,
			Sleep: func(time.Duration) {},
		},
		apply: true, managedRoot: filepath.Join(home, ".local", "share", "pfm", "install"), stamp: "fixture",
	}
	wantErr := "config for Codex is a dangling symlink: " + codexConfig + "\nMCP config is a dangling symlink: " + codexConfig
	if err := errors.Join(
		append([]error{installer.install(context.Background())}, installer.deferred...)...); err == nil ||
		err.Error() != wantErr {
		t.Fatalf("install error = %v, want the retained deferred wireMCP failure %q", err, wantErr)
	}
	wantCalls := []string{
		"systemctl --user show --property=ActiveState --value pfm-statusline.service",
		"systemctl --user show-environment",
		"systemctl --user is-active --quiet pfm-mcp.service",
		"systemctl --user is-enabled --quiet pfm-mcp.service",
		"systemctl --user is-failed --quiet pfm-mcp.service",
		"systemctl --user show-environment",
		"systemctl --user daemon-reload",
		"systemctl --user enable --now pfm-name-sync.path pfm-name-sync.timer pfm-schedule.timer",
		"systemctl --user enable --now pfm-statusline.service",
		"systemctl --user show --property=ActiveState --value pfm-schedule.timer",
		"systemctl --user show-environment",
	}
	if !slices.Equal(runner.calls, wantCalls) {
		t.Fatalf("wireMCP failure calls =\n%q\nwant every unit enabled\n%q", runner.calls, wantCalls)
	}
}

// TestInstallRegistersCrosschatInAFreshCodexHome: one fence at the end of the
// file holding crosschat's server, the one a Codex chat's messages arrive through.
func TestInstallRegistersCrosschatInAFreshCodexHome(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	canonical := filepath.Join(home, ".claude")
	writeFixture(t, filepath.Join(canonical, "settings.json"), `{}`)
	if _, err := Run(context.Background(), Options{
		Mode: ModeApply, Home: home, ConfigDir: canonical,
		Runner: &fakeRunner{}, Stdout: io.Discard, ConfigPath: testConfigPath(t),
	}); err != nil {
		t.Fatal(err)
	}
	codexConfig := readFixture(t, filepath.Join(home, ".codex", "config.toml"))
	want := strings.Split(strings.TrimSuffix(codexCrosschatFence(home), "\n"), "\n")
	lines := strings.Split(strings.TrimSuffix(codexConfig, "\n"), "\n")
	if !slices.Equal(lines[max(len(lines)-len(want), 0):], want) {
		t.Fatalf("Codex config does not end in crosschat's fence %q:\n%s", want, codexConfig)
	}
	_, fenced, _ := strings.Cut(codexConfig, mcpFenceBegin)
	wantOutputLines(t, mcpFenceBegin+fenced, want, "mcp_servers", "crosschat", "args = ", "env_vars = ", "url = ")
}

// A Codex home with crosschat's plugin on gets that plugin's server alone, and it reads as registered.
func TestInstallLeavesCrosschatToItsCodexPlugin(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "config.toml")
	const plugin = "[plugins.\"crosschat@professor\"]\nenabled = true\n"
	writeFixture(t, path, plugin+codexCrosschatFence(home))
	installer := codexMCPEngine(home, filepath.Dir(path))
	if err := installer.writeMCPCodeConfig(harvesterServer{}); err != nil {
		t.Fatal(err)
	}
	if got := readFixture(t, path); got != plugin {
		t.Fatalf("Codex config = %q, want the plugin alone %q", got, plugin)
	}
	if state, err := InspectCodexCrosschat(path, home); err != nil || state != MCPClientPlugin {
		t.Fatalf("InspectCodexCrosschat() = %q, %v; want %q", state, err, MCPClientPlugin)
	}
}
