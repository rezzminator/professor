//go:build jail

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

type runJail struct {
	root    string
	tmuxDir string
	binDir  string
}

func TestRunJailPinsPFMConfig(t *testing.T) {
	foreign := filepath.Join(t.TempDir(), "pfm.config.json")
	t.Setenv(paths.EnvConfig, foreign)
	jail := newRunJail(t)
	want := filepath.Join(jail.root, "home", pfmconfig.FileName)
	if got := os.Getenv(paths.EnvConfig); got != want {
		t.Fatalf("PFM_CONFIG=%q, want jailed config %q", got, want)
	}
}

func newRunJail(t *testing.T) *runJail {
	t.Helper()
	// /tmp, not t.TempDir(): a tmux socket path must stay inside the ~100
	// byte sun_path limit, which the test-name-derived TempDir blows past.
	root, err := os.MkdirTemp("/tmp", "ccfrun")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })

	jail := &runJail{
		root: root,
		// tmux-<uid> is tmux's own convention under TMUX_TMPDIR, and the fleet
		// scan reaches a server with `-L <socket>` while spawn creates it with
		// `-S <dir>/<socket>`. Naming the directory anything else makes those
		// two disagree, and a chat pfm just started becomes one it cannot
		// find.
		tmuxDir: filepath.Join(root, "tmux-"+strconv.Itoa(os.Getuid())),
		binDir:  filepath.Join(root, "bin"),
	}
	for _, directory := range []string{
		jail.tmuxDir,
		jail.binDir,
		filepath.Join(root, "home"),
		pfmconfig.DefaultAccountDir(filepath.Join(root, "home"), 1),
		filepath.Join(root, "claude"),
		filepath.Join(root, "codex"),
		filepath.Join(root, "sid"),
		filepath.Join(root, "proc"),
		filepath.Join(root, "work"),
	} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, body string) {
		if err := testjail.WriteExecutable(
			filepath.Join(jail.binDir, name),
			[]byte(body),
			0o700,
		); err != nil {
			t.Fatal(err)
		}
	}
	// Engines pfm resolves and nothing here starts.
	write("codex", "#!/bin/sh\nexit 1\n")
	write("claude", "#!/bin/sh\nexit 1\n")
	if err := os.WriteFile(
		filepath.Join(root, "codex", "auth.json"),
		[]byte(`{"tokens":{"access_token":"fixture","account_id":"fixture"}}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(root, "home")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(configDir, pfmconfig.FileName),
		[]byte(`{"version":2,"ask":{"engine":"claude"},"claude":{"systemPrompt":"production"}}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := paths.WriteSourceRepoMarker(configDir, filepath.Join(root, "work")); err != nil {
		t.Fatal(err)
	}

	// The engine stubs go on PATH BEFORE anything drives the CLI, and every
	// self-identifying variable is cleared: a spawn made from inside this
	// chat must not inherit its tmux server, pane, or chat identity.
	t.Setenv("PATH", jail.binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv(paths.EnvConfig, filepath.Join(configDir, pfmconfig.FileName))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "home", ".config"))
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("TMUX_TMPDIR", root)
	t.Setenv("PFM_HOME", filepath.Join(root, "home"))
	t.Setenv("PFM_CACHE_DB", filepath.Join(root, "pfm-cache.db"))
	t.Setenv("PFM_SID_DIR", filepath.Join(root, "sid"))
	t.Setenv("PFM_CLAUDE_ROOTS", filepath.Join(root, "claude"))
	t.Setenv("PFM_CODEX_ROOT", filepath.Join(root, "codex"))
	t.Setenv("PFM_TMUX_DIR", jail.tmuxDir)
	t.Setenv("PFM_PROC_ROOT", filepath.Join(root, "proc"))
	return jail
}

// killSockets takes down every server this test started, so a jail never
// leaves a tmux server behind holding the temp directory open.
func (jail *runJail) killSockets(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(jail.tmuxDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		_ = exec.Command(
			"tmux",
			"-S", filepath.Join(jail.tmuxDir, entry.Name()),
			"kill-server",
		).Run()
	}
}
