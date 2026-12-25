package main

import (
	"os"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestTheAmbientEnvironmentKeepsFiveNames(t *testing.T) {
	got := ambientEnv("/o", &paths.MapEnv{Values: map[string]string{
		"HOME":                  "/home/me",
		"ANTHROPIC_API_KEY":     "k",
		"PFM_DEV_FENCE":         "",
		"GITHUB_ACTIONS":        "true",
		"RUNNER_ENVIRONMENT":    "x",
		"PFM_TEST_ARTIFACT_DIR": "/o/profile",
		"PFM_HOME":              "/h",
		"PFM_TEST_TIER":         "unit",
	}})
	want := []string{
		"HOME=/o/ambient/home", "PATH=/o/ambient/bin", "HERDR_BIN_PATH=/o/ambient/bin/herdr", "CLAUDECODE=1",
		"CLAUDE_CONFIG_DIR=/o/ambient/home/.claude", "CODEX_HOME=/o/ambient/home/.codex",
		"TMUX=/o/ambient/tmux/default,4242,0", "TMUX_PANE=%9", "SHELL=/o/ambient/bin/zsh",
		"PFM_TEST_ARTIFACT_DIR=/o/profile", "PFM_DEV_FENCE=", "GITHUB_ACTIONS=true", "RUNNER_ENVIRONMENT=x",
		"PFM_TEST_TIER=unit",
	}
	if !slices.Equal(got, want) {
		t.Errorf("environment\n got %q\nwant %q", got, want)
	}
}

// Every executable a shell would find on the caller's PATH leads to the tripwire, and nothing else does.
func TestTripwiresStandBehindEveryTool(t *testing.T) {
	root := t.TempDir()
	out := root + "/out"
	for name, mode := range map[string]os.FileMode{
		"a/git": 0o755, "b/git": 0o755, "b/tmux": 0o700, "b/notes": 0o644, "b/a b": 0o755, "b/.hidden": 0o755, "b/[": 0o755,
	} {
		writeFixture(t, root+"/"+name, "")
		if err := os.Chmod(root+"/"+name, mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(root+"/b/dir", 0o755); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{root + "/b/linked": root + "/a/git", root + "/b/dangling": root + "/none"} {
		if err := os.Symlink(to, link); err != nil {
			t.Fatal(err)
		}
	}
	if err := plantAmbient(out, root+"/a:"+root+"/missing:"+root+"/b"); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(out + "/ambient/bin")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		target, err := os.Readlink(out + "/ambient/bin/" + entry.Name())
		if err != nil || target != out+"/ambient/tripwire" {
			t.Errorf("%s leads to %q, %v", entry.Name(), target, err)
		}
		names = append(names, entry.Name())
	}
	if want := []string{"git", "linked", "tmux"}; !slices.Equal(names, want) {
		t.Errorf("planted %q, want %q", names, want)
	}
	for _, dir := range []string{"/ambient/home", "/profile"} {
		if entries, err := os.ReadDir(out + dir); err != nil || len(entries) != 0 {
			t.Errorf("%s holds %v, %v; want an empty directory", dir, entries, err)
		}
	}
}
