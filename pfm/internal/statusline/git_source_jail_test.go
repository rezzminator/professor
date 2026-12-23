//go:build jail

package statusline

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/gitroot"
)

// The real git on real checkouts: what each reads as, and that a repository's
// submodules cost no process of their own.
func TestGitSourceReadsRealCheckoutsInOneProcess(t *testing.T) {
	root := t.TempDir()
	git := func(directory string, args ...string) {
		t.Helper()
		argv := append([]string{
			"-C", directory, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test",
			"-c", "commit.gpgsign=false", "-c", "protocol.file.allow=always",
		}, args...)
		if _, err := (commandRunner{}).Output(context.Background(), "git", argv...); err != nil {
			t.Fatalf("prepare %v: %v", args, err)
		}
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"library", "repo"} {
		git(root, "init", "-b", "main", name)
		write(name+"/tracked", "one\n")
		git(filepath.Join(root, name), "add", ".")
		git(filepath.Join(root, name), "commit", "-m", "first")
	}
	repo := filepath.Join(root, "repo")
	git(repo, "submodule", "add", filepath.Join(root, "library"), "one")
	git(repo, "submodule", "add", filepath.Join(root, "library"), "two")
	git(repo, "commit", "-m", "submodules")
	git(repo, "worktree", "add", "--detach", filepath.Join(root, "linked"))
	git(root, "clone", "--bare", repo, filepath.Join(root, "bare", ".git"))
	write("repo/one/tracked", "edited inside\n")
	write("repo/tracked", "two\n")
	write("repo/staged", "new\n")
	git(repo, "add", "staged")
	commit, err := (commandRunner{}).Output(context.Background(), "git", "-C", repo, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	// An inherited selector must not steer the read into another repository.
	t.Setenv("GIT_DIR", filepath.Join(root, "library", ".git"))
	for _, tc := range []struct {
		directory string
		want      gitStatus
	}{
		{"repo", gitStatus{Branch: "main", Staged: 1, Modified: 1}},
		{"repo/one", gitStatus{Branch: "main", Modified: 1}},
		{"linked", gitStatus{Branch: string(commit[:7])}},
		{"bare", gitStatus{}},
	} {
		t.Run(tc.directory, func(t *testing.T) {
			trace := filepath.Join(t.TempDir(), "trace")
			t.Setenv("GIT_TRACE2_EVENT", trace)
			top, err := gitroot.Checkout(filepath.Join(root, tc.directory))
			if err != nil {
				t.Fatal(err)
			}
			got, err := gitSource(commandRunner{}).Fetch(context.Background(), top)
			if err != nil || got != tc.want {
				t.Fatalf("%s = %+v, err %v; want %+v", top, got, err, tc.want)
			}
			want := []string{
				"-C", top, "--no-optional-locks", "status", "--porcelain=v2", "--branch",
				"--untracked-files=no", "--ignore-submodules=dirty",
			}
			if started := tracedGit(t, trace); len(started) != 1 || !slices.Equal(started[0][1:], want) {
				t.Fatalf("git processes %q, want one status", started)
			}
		})
	}
}

// tracedGit is the argv of every git process a GIT_TRACE2_EVENT file names.
func tracedGit(t *testing.T, path string) [][]string {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	var started [][]string
	for lines := bufio.NewScanner(file); lines.Scan(); {
		var event struct {
			Event string   `json:"event"`
			Argv  []string `json:"argv"`
		}
		if err := json.Unmarshal(lines.Bytes(), &event); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if event.Event == "start" {
			started = append(started, event.Argv)
		}
	}
	return started
}
