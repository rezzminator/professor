package gitroot

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testjail/fakegit"
)

func TestRepoRootMapsEveryPlaceInARepositoryToItsMainCheckout(t *testing.T) {
	fixture := testjail.GitRepoWithWorktrees(t, &fakegit.Runner{}, "acme")
	base, repo, subdir, inner, outer := fixture.Base, fixture.Repo, fixture.Subdir, fixture.Inner, fixture.Outer
	plain := filepath.Join(base, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, testCase := range []struct {
		name, dir, want string
	}{
		{"non-git dir", plain, plain},
		{"repo root", repo, repo},
		{"repo subdirectory", subdir, repo},
		{"worktree under .worktrees", filepath.Join(inner, "src"), repo},
		{"second repository", fixture.Other, fixture.Other},
		{"worktree outside the repo", outer, repo},
		{"deleted worktree", filepath.Join(repo, ".worktrees", "gone", "pfm"), repo},
		{"deleted worktree root", filepath.Join(repo, ".worktrees", "gone"), repo},
		{"deleted plain dir", filepath.Join(base, "vanished"), filepath.Join(base, "vanished")},
		{"relative dir", "acme/src", "acme/src"},
	} {
		if got := RepoRoot(testCase.dir); got != testCase.want {
			t.Errorf("%s: RepoRoot(%q) = %q, want %q", testCase.name, testCase.dir, got, testCase.want)
		}
	}
	if main, ok := MainCheckout(repo); ok {
		t.Errorf("MainCheckout(main checkout) = %q, true; want not a linked worktree", main)
	}
}

// A .git file whose gitdir cannot be followed falls back to the directory
// holding it, never to an error or a walk past it.
func TestRepoRootFallsBackOnAnUnreadableGitFile(t *testing.T) {
	root := filepath.Join(t.TempDir(), "broken")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: /nonexistent/gitdir\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := RepoRoot(filepath.Join(root, "sub")); got != root {
		t.Fatalf("RepoRoot under a dangling .git file = %q, want %q", got, root)
	}
}

func TestProjectLabelsADirectoryByItsRepository(t *testing.T) {
	base := t.TempDir()
	repo := filepath.Join(base, "acme")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	subdir := filepath.Join(repo, "src")
	if err := os.MkdirAll(subdir, 0o755); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(base, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture := testjail.GitRepoWithWorktrees(t, &fakegit.Runner{}, "acme")

	for _, testCase := range []struct {
		name, dir, wantRoot, wantName string
	}{
		{"repository subdirectory", subdir, repo, "acme"},
		{"plain directory", plain, plain, "plain"},
		{"empty directory", "", "", "?"},
		{"filesystem root", string(filepath.Separator), string(filepath.Separator), "?"},
		{"linked worktree", fixture.Inner, fixture.Repo, "acme"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			root, name := Project(testCase.dir)
			if root != testCase.wantRoot || name != testCase.wantName {
				t.Fatalf("Project(%q) = (%q, %q), want (%q, %q)",
					testCase.dir, root, name, testCase.wantRoot, testCase.wantName)
			}
		})
	}
}

func TestCheckoutNamesTheCheckoutItself(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(path string) string { return filepath.Join(base, path) }
	for _, dir := range []string{"repo/.git", "repo/src", "repo/sub/deep", "repo/stray/.git", "plain"} {
		if err := os.MkdirAll(at(dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{"repo/.git/HEAD": "ref: refs/heads/main\n", "repo/sub/.git": "gitdir: ../.git/modules/sub\n"} {
		if err := os.WriteFile(at(path), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(at("repo/src"), at("link")); err != nil {
		t.Fatal(err)
	}
	for _, testCase := range []struct{ name, dir, want, err string }{
		{name: "top", dir: at("repo"), want: at("repo")},
		{name: "subdirectory", dir: at("repo/src"), want: at("repo")},
		{name: "through a symlink", dir: at("link"), want: at("repo")},
		{name: "submodule or linked worktree", dir: at("repo/sub/deep"), want: at("repo/sub")},
		{name: "a .git with no HEAD is no repository", dir: at("repo/stray"), want: at("repo")},
		{name: "outside", dir: at("plain")},
		{name: "missing", dir: at("gone"), err: "lstat " + at("gone") + ": no such file or directory"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := Checkout(testCase.dir)
			text := ""
			if err != nil {
				text = err.Error()
			}
			if got != testCase.want || text != testCase.err {
				t.Fatalf("Checkout(%q) = %q, %q; want %q, %q", testCase.dir, got, text, testCase.want, testCase.err)
			}
		})
	}
}
