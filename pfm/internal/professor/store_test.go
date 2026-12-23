package professor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmpaths "github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func TestStoreSHAWithRunnerUsesScriptedGit(t *testing.T) {
	t.Setenv("GIT_DIR", "/foreign/.git")
	t.Setenv("GIT_INDEX_FILE", "/foreign/index")
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	fake := &deps.FakeRunner{}
	binary := "scripted-git"
	fake.ScriptLookPath("git", binary, nil)
	fake.Script([]string{binary, "rev-parse", "--short", "HEAD"}, deps.RunResult{Stdout: []byte("scripted-sha\n")}, nil)
	got, err := storeSHAWithRunner(root, fake)
	if err != nil {
		t.Fatalf("storeSHAWithRunner() error = %v", err)
	}
	if got != "scripted-sha" {
		t.Fatalf("storeSHAWithRunner() = %q, want scripted-sha", got)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Opts.Dir != root {
		t.Fatalf("Git calls = %#v, want one call in %q", calls, root)
	}
	for _, entry := range calls[0].Opts.Env {
		if strings.HasPrefix(entry, "GIT_DIR=") || strings.HasPrefix(entry, "GIT_INDEX_FILE=") {
			t.Fatalf("inherited repository entry = %q", entry)
		}
	}
}

func TestStoreSHAWithRunnerReportsGitExitAndStartFailures(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	binary := "scripted-git"

	t.Run("nonzero exit", func(t *testing.T) {
		fake := &deps.FakeRunner{}
		fake.ScriptLookPath("git", binary, nil)
		fake.Script(
			[]string{binary, "rev-parse", "--short", "HEAD"},
			deps.RunResult{ExitCode: 128, Stderr: []byte("fatal: no HEAD\n")},
			nil,
		)
		_, err := storeSHAWithRunner(root, fake)
		if got, want := strings.ReplaceAll(
			fmt.Sprint(err),
			root,
			"{root}",
		), "UNREADABLE blueprint git state {root}: git exited with status 128: fatal: no HEAD"; got != want {
			t.Fatalf("storeSHAWithRunner() error = %q, want %q", got, want)
		}
	})

	t.Run("start failure", func(t *testing.T) {
		fake := &deps.FakeRunner{}
		fake.ScriptLookPath("git", binary, nil)
		fake.Script(
			[]string{binary, "rev-parse", "--short", "HEAD"},
			deps.RunResult{ExitCode: -1},
			errors.New("git unavailable"),
		)
		_, err := storeSHAWithRunner(root, fake)
		if got, want := strings.ReplaceAll(
			fmt.Sprint(err),
			root,
			"{root}",
		), "UNREADABLE blueprint git state {root}: git unavailable: "; got != want {
			t.Fatalf("storeSHAWithRunner() error = %q, want %q", got, want)
		}
	})
}

func TestStoreSHAWithRunnerPassesFenceGitEnvironment(t *testing.T) {
	t.Setenv("GIT_DIR", "/foreign/.git")
	root := t.TempDir()
	gitDir := filepath.Join(t.TempDir(), "git-common")
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(pfmpaths.EnvDevRepoWorkTree, root)
	t.Setenv(pfmpaths.EnvDevRepoGitDir, gitDir)

	fake := &deps.FakeRunner{}
	binary := "scripted-git"
	fake.ScriptLookPath("git", binary, nil)
	fake.Script(
		[]string{binary, "rev-parse", "--short", "HEAD"},
		deps.RunResult{Stdout: []byte("fenced-sha\n")},
		nil,
	)
	got, err := storeSHAWithRunner(root, fake)
	if err != nil {
		t.Fatalf("storeSHAWithRunner() error = %v", err)
	}
	if got != "fenced-sha" {
		t.Fatalf("storeSHAWithRunner() = %q, want fenced-sha", got)
	}
	calls := fake.Calls()
	if len(calls) != 1 {
		t.Fatalf("Git calls = %#v, want one call", calls)
	}
	if calls[0].Opts.Dir != root {
		t.Fatalf("Git Dir = %q, want %q", calls[0].Opts.Dir, root)
	}
	gitDirs := 0
	for _, entry := range calls[0].Opts.Env {
		if strings.HasPrefix(entry, "GIT_DIR=") {
			gitDirs++
		}
	}
	if gitDirs != 1 {
		t.Fatalf("GIT_DIR entries = %d, want exactly one: %q", gitDirs, calls[0].Opts.Env)
	}
	if got := environmentValue(calls[0].Opts.Env, "GIT_DIR"); got != gitDir {
		t.Fatalf("GIT_DIR = %q, want %q", got, gitDir)
	}
	if got := environmentValue(calls[0].Opts.Env, "GIT_WORK_TREE"); got != root {
		t.Fatalf("GIT_WORK_TREE = %q, want %q", got, root)
	}
}

func TestAdoptGitFiltersInheritedRepository(t *testing.T) {
	t.Setenv("GIT_DIR", "/foreign/.git")
	fake := &deps.FakeRunner{}
	fake.ScriptLookPath("git", "scripted-git", nil)
	fake.Script([]string{"scripted-git", "rev-parse", "HEAD"}, deps.RunResult{Stdout: []byte("sha\n")}, nil)
	root := t.TempDir()
	if _, _, err := adoptGit(fake, root, "rev-parse", "HEAD"); err != nil {
		t.Fatal(err)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Opts.Env == nil {
		t.Fatalf("Git calls = %#v, want one call with an explicit environment", calls)
	}
	for _, entry := range calls[0].Opts.Env {
		if strings.HasPrefix(entry, "GIT_DIR=") {
			t.Fatalf("inherited repository entry = %q", entry)
		}
	}
}

// TestBlueprintGitNamesAMissingGit: with no git on PATH every blueprint Git
// read reports the missing binary and runs nothing.
func TestBlueprintGitNamesAMissingGit(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	notFound := `git not found: exec: "git": executable file not found in $PATH`
	fake := &deps.FakeRunner{}
	wantSHA := "UNREADABLE blueprint git state " + root + ": " + notFound
	if _, err := storeSHAWithRunner(root, fake); err == nil || err.Error() != wantSHA {
		t.Fatalf("storeSHAWithRunner error = %v, want %q", err, wantSHA)
	}
	if _, _, err := adoptGit(fake, root, "rev-parse", "HEAD"); err == nil || err.Error() != "adopt Git: "+notFound {
		t.Fatalf("adoptGit error = %v, want %q", err, "adopt Git: "+notFound)
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Fatalf("Git calls = %#v, want none without a git binary", calls)
	}
}

func environmentValue(environment []string, name string) string {
	for _, entry := range environment {
		if key, value, found := strings.Cut(entry, "="); found && key == name {
			return value
		}
	}
	return ""
}

func TestHashTemplateUsesExactBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "template.md")
	if err := os.WriteFile(path, []byte("tokens {INTACT}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := HashTemplate(path)
	if err != nil {
		t.Fatalf("HashTemplate() error = %v", err)
	}
	if want := "sha256:412cbdff5f79034e7859d0a78867404b09b44d2a46c8f38509ae8dc169563df6"; got != want {
		t.Fatalf("HashTemplate() = %q, want %q", got, want)
	}
}

func TestHashTemplateNamesUnreadableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "template.md")
	if err := os.WriteFile(path, []byte("secret\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	_, err := HashTemplate(path)
	if got, want := strings.ReplaceAll(
		fmt.Sprint(err),
		filepath.Dir(path),
		"{dir}",
	), "UNREADABLE {dir}/template.md: read {dir}/template.md: permission denied"; got != want {
		t.Fatalf("HashTemplate() error = %q, want %q", got, want)
	}
}

func TestResolveStoreDefaultsToSelfHostedUnknownWithoutGit(t *testing.T) {
	home := t.TempDir()
	blueprint := filepath.Join(home, ".professor")
	if err := os.MkdirAll(filepath.Join(blueprint, "templates", "project"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blueprint, "VERSION"), []byte("0.65.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := ResolveStore(t.TempDir(), home)
	if err != nil {
		t.Fatalf("ResolveStore() error = %v", err)
	}
	if store.Root != blueprint || store.Version != "0.65.0" || store.SHA != "self-hosted@unknown" {
		t.Fatalf("ResolveStore() = %#v", store)
	}
}

func TestStoreSHAUsesFenceGitContractForLinkedWorktree(t *testing.T) {
	linkedRoot, gitDir, want := linkedWorktreeStoreFixture(t)
	t.Setenv(pfmpaths.EnvDevRepoWorkTree, "  "+linkedRoot+"  ")
	t.Setenv(pfmpaths.EnvDevRepoGitDir, "  "+gitDir+"  ")

	got, err := storeSHA(linkedRoot)
	if err != nil {
		t.Fatalf("storeSHA() error = %v", err)
	}
	if got != want {
		t.Fatalf("storeSHA() = %q, want %q", got, want)
	}
}

func TestStoreSHAUsesFenceGitContractForSymlinkedBlueprintRoot(t *testing.T) {
	linkedRoot, gitDir, want := linkedWorktreeStoreFixture(t)
	alias := filepath.Join(t.TempDir(), "blueprint")
	if err := os.Symlink(linkedRoot, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv(pfmpaths.EnvDevRepoWorkTree, linkedRoot)
	t.Setenv(pfmpaths.EnvDevRepoGitDir, gitDir)

	got, err := storeSHA(alias)
	if err != nil {
		t.Fatalf("storeSHA() error = %v", err)
	}
	if got != want {
		t.Fatalf("storeSHA() = %q, want %q", got, want)
	}
}

func linkedWorktreeStoreFixture(t *testing.T) (string, string, string) {
	t.Helper()
	repository := filepath.Join(t.TempDir(), "repository")
	runStoreGit(t, "init", "-q", repository)
	runStoreGit(t, "-C", repository, "config", "user.email", "fixture.invalid")
	runStoreGit(t, "-C", repository, "config", "user.name", "fixture-identity")
	if err := os.WriteFile(filepath.Join(repository, "tracked.txt"), []byte("fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runStoreGit(t, "-C", repository, "add", "tracked.txt")
	runStoreGit(t, "-C", repository, "commit", "-qm", "fixture")

	linkedRoot := filepath.Join(t.TempDir(), "linked-worktree")
	runStoreGit(t, "-C", repository, "worktree", "add", "--detach", "-q", linkedRoot, "HEAD")
	gitDir := runStoreGit(t, "-C", linkedRoot, "rev-parse", "--git-dir")
	want := runStoreGit(t, "-C", linkedRoot, "rev-parse", "--short", "HEAD")
	if err := os.WriteFile(
		filepath.Join(linkedRoot, ".git"),
		[]byte("gitdir: /nonexistent/host/path\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	return linkedRoot, gitDir, want
}

func TestStoreSHAKeepsBrokenGitFileUnreadableWithoutFenceContract(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, ".git"),
		[]byte("gitdir: /nonexistent/host/path\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv(pfmpaths.EnvDevRepoWorkTree, "")
	t.Setenv(pfmpaths.EnvDevRepoGitDir, "")

	got, err := storeSHA(root)
	if err == nil || !strings.Contains(err.Error(), "UNREADABLE blueprint git state") {
		t.Fatalf("storeSHA() = %q, %v; want UNREADABLE error", got, err)
	}
	if got == UnknownSelfHostedSHA {
		t.Fatalf("storeSHA() = %q; broken git metadata must not look absent", got)
	}
}

func runStoreGit(t *testing.T, arguments ...string) string {
	t.Helper()
	return storeGit.Must(t, "", arguments...)
}

type boundedStoreRunner struct {
	deps.Runner
	deadline time.Time
	bounded  bool
}

func (runner *boundedStoreRunner) Run(ctx context.Context, _ []string, _ deps.RunOptions) (deps.RunResult, error) {
	deadline, ok := ctx.Deadline()
	runner.deadline, runner.bounded = deadline, ok
	return deps.RunResult{Stdout: []byte("scripted-sha\n")}, nil
}

func TestStoreSHAWithRunnerBoundsItsGitProbe(t *testing.T) {
	testwait.ExactBounds(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	fake := &deps.FakeRunner{}
	fake.ScriptLookPath("git", "scripted-git", nil)
	runner := &boundedStoreRunner{Runner: fake}
	before := time.Now()
	sha, err := storeSHAWithRunner(root, runner)
	after := time.Now()
	// The deadline is the call's own instant plus its bound, so it sits after the instant before the
	// call and no later than the instant after it plus a minute, whatever the host's load.
	if runner.bounded && (!runner.deadline.After(before) || runner.deadline.After(after.Add(time.Minute))) {
		runner.bounded = false
	}
	if err != nil || sha != "scripted-sha" || !runner.bounded {
		t.Fatalf(
			"store git probe sha=%q err=%v bounded=%v, want scripted-sha under a finite deadline",
			sha,
			err,
			runner.bounded,
		)
	}
}
