package fakegit

import (
	"context"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// TestFakeGitDescribeAndAncestry: describe names the nearest tag, an annotated
// one first on a shared commit, and fails with no tag; merge-base answers
// --is-ancestor by exit code.
func TestFakeGitDescribeAndAncestry(t *testing.T) {
	git, repo := newFakeGitRepo(t)
	if result := fakeGitRun(
		t,
		git,
		repo,
		[]string{},
		"describe",
		"--tags",
		"--abbrev=0",
		"HEAD",
	); result.ExitCode != 128 {
		t.Fatalf("describe on an unborn branch: exit %d, want 128", result.ExitCode)
	}
	first := commitFakeGitFiles(t, git, repo, "A", map[string]string{"a": "a\n"})
	if result := fakeGitRun(
		t,
		git,
		repo,
		[]string{},
		"describe",
		"--tags",
		"--abbrev=0",
		"HEAD",
	); result.ExitCode != 128 {
		t.Fatalf("describe with no tag: exit %d, want 128", result.ExitCode)
	}
	git.Must(t, repo, "tag", "v0.9.0")
	git.Must(t, repo, "tag", "-a", "-m", "nightly", "nightly")
	second := commitFakeGitFiles(t, git, repo, "B", map[string]string{"a": "b\n"})
	git.Must(t, repo, "tag", "v0.10.0")
	for rev, want := range map[string]string{first: "nightly", second: "v0.10.0"} {
		if got := git.Must(t, repo, "describe", "--tags", "--abbrev=0", rev); got != want {
			t.Errorf("describe %s = %q, want %q", rev, got, want)
		}
	}
	for _, tc := range []struct {
		ancestor, descendant string
		code                 int
	}{{first, second, 0}, {second, first, 1}, {second, second, 0}} {
		result := fakeGitRun(t, git, repo, []string{}, "merge-base", "--is-ancestor", tc.ancestor, tc.descendant)
		if result.ExitCode != tc.code {
			t.Errorf(
				"merge-base --is-ancestor %s %s: exit %d, want %d",
				tc.ancestor,
				tc.descendant,
				result.ExitCode,
				tc.code,
			)
		}
	}
	if got := git.Must(t, repo, "tag", "--list"); got != "nightly\nv0.10.0\nv0.9.0" {
		t.Fatalf("tag --list = %q, want the three tags sorted", got)
	}
}

// TestFakeGitShowReadsACommitsFile: show prints the bytes a commit holds and
// refuses a path the commit lacks in git's two wordings, on disk or not.
func TestFakeGitShowReadsACommitsFile(t *testing.T) {
	git, repo := newFakeGitRepo(t)
	commitFakeGitFiles(t, git, repo, "A", map[string]string{"pins/a.md": "pinned\n"})
	writeFakeGitFile(t, repo, "pins/b.md", "untracked\n")
	for _, row := range []struct {
		spec, stdout, stderr string
		exit                 int
	}{
		{"HEAD:pins/a.md", "pinned\n", "", 0},
		{"HEAD:pins/b.md", "", "fatal: path 'pins/b.md' exists on disk, but not in 'HEAD'\n", 128},
		{"HEAD:pins/c.md", "", "fatal: path 'pins/c.md' does not exist in 'HEAD'\n", 128},
		{"v9:pins/a.md", "", "fatal: invalid object name 'v9'.\n", 128},
	} {
		result := fakeGitRun(t, git, repo, []string{}, "show", row.spec)
		if string(result.Stdout) != row.stdout || string(result.Stderr) != row.stderr || result.ExitCode != row.exit {
			t.Errorf("show %s = exit %d stdout %q stderr %q; want exit %d stdout %q stderr %q", row.spec,
				result.ExitCode, result.Stdout, result.Stderr, row.exit, row.stdout, row.stderr)
		}
	}
	if _, err := git.Run(
		context.Background(),
		[]string{"git", "show", "HEAD:pins"},
		deps.RunOptions{Dir: repo},
	); err == nil {
		t.Fatal("show of a directory ran; want an error naming it outside the model")
	}
}
