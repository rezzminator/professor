package action

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func configuredMachinePolicy(home string) pfmconfig.Config {
	configDir := filepath.Join(home, "profiles", "account 42")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		panic(fmt.Sprintf("fixture account dir %s: %v", configDir, err))
	}
	// A real executable, so ClaudeSpawn.Command resolves the configured binary.
	claudeBinary := filepath.Join(home, "tools", "claude enterprise")
	if err := os.MkdirAll(filepath.Dir(claudeBinary), 0o700); err != nil {
		panic(fmt.Sprintf("fixture tools dir %s: %v", filepath.Dir(claudeBinary), err))
	}
	if err := testjail.WriteExecutableNeverRun(claudeBinary, []byte("#!/bin/sh\n"), 0o755); err != nil {
		panic(fmt.Sprintf("fixture claude binary %s: %v", claudeBinary, err))
	}
	return pfmconfig.Config{
		Version: pfmconfig.Version,
		Accounts: []pfmconfig.Account{{
			ID:        42,
			ConfigDir: configDir,
		}},
		CodexAccounts: []pfmconfig.CodexAccount{{
			ID:   42,
			Home: filepath.Join(home, "codex", "account 42"),
		}},
		Claude: pfmconfig.Claude{
			PermissionMode: pfmconfig.PermissionPrompt,
			Binary:         claudeBinary,
		},
		Codex: pfmconfig.Codex{
			Yolo:   false,
			Binary: "/opt/tools/codex safe",
		},
		Sources: map[string]pfmconfig.Source{
			"accounts":              pfmconfig.SourceFile,
			"claude.permissionMode": pfmconfig.SourceFile,
			"claude.binary":         pfmconfig.SourceFile,
			"codex.yolo":            pfmconfig.SourceFile,
			"codex.binary":          pfmconfig.SourceFile,
		},
	}
}

func TestHeadlessRunUsesConfiguredClaudeAndCodexPolicy(t *testing.T) {
	home := t.TempDir()
	machine := configuredMachinePolicy(home)
	claude, err := HeadlessRun(HeadlessRequest{
		Engine:         pfmengine.Claude,
		Name:           "configured worker",
		CWD:            "/work/project",
		Prompt:         "inspect the configured account",
		Home:           home,
		PrimaryAccount: 42,
		Config:         machine,
	})
	if err != nil {
		t.Fatalf("HeadlessRun(Claude) error = %v", err)
	}
	codex, err := HeadlessRun(HeadlessRequest{
		Engine:         pfmengine.Codex,
		Name:           "configured codex",
		CWD:            "/work/project",
		Home:           home,
		PrimaryAccount: 42,
		Config:         machine,
	})
	if err != nil {
		t.Fatalf("HeadlessRun(Codex) error = %v", err)
	}
	if !claude.PromptOnCommandLine {
		t.Error("headless Claude plan does not prompt on its command line")
	}
	actionGolden(t, "action_headless_configured_policy.txt", rooted(t, claude.Run+"\n"+codex.Run+"\n"))
}

func TestConfiguredMachinePolicyCreatesAccountDir(t *testing.T) {
	home := t.TempDir()
	machine := configuredMachinePolicy(home)
	dir := filepath.Join(home, "profiles", "account 42")
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("fixture account dir %s: %v", dir, err)
	}
	if machine.Accounts[0].ConfigDir != dir || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("configured dir = %q, mode = %v; want %s (0700)", machine.Accounts[0].ConfigDir, info.Mode(), dir)
	}
}

func TestConfiguredMachinePolicyAccountDirFailure(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "profiles", "account 42")
	if err := os.WriteFile(filepath.Dir(dir), []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantErr := os.MkdirAll(dir, 0o700)
	if wantErr == nil {
		t.Fatal("blocked parent accepted as an account directory")
	}
	defer func() {
		if got, want := fmt.Sprint(recover()), fmt.Sprintf("fixture account dir %s: %v", dir, wantErr); got != want {
			t.Fatalf("fixture panic = %q, want %q", got, want)
		}
	}()
	configuredMachinePolicy(home)
}
