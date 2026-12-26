//go:build e2e

package e2e

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	pfmpaths "github.com/rezzminator/professor/pfm/internal/paths"
)

var sharedStage = struct {
	once sync.Once
	path string
	err  error
}{}

var e2eStageRoot string

// leftOutOfFixtures are git pathspecs for what no install, update, rollback,
// doctor or build of ./cmd/pfm reads: left out of every fixture to keep it small.
var leftOutOfFixtures = []string{
	".", ":(exclude,glob)docs/img/**", ":(exclude,glob)**/*_test.go", ":(exclude,glob)**/testdata/**",
}

func sourceRepo(t *testing.T) string {
	t.Helper()
	root, workTree, gitDir := sourceRepoRoot(t)
	return prepareSourceRepoWithGit(t, root, workTree, gitDir)
}

func sourceRepoRoot(t *testing.T) (root, workTree, gitDir string) {
	t.Helper()
	if explicit := strings.TrimSpace(os.Getenv(e2eSourceRepo)); explicit != "" {
		root, err := filepath.Abs(explicit)
		if err != nil {
			t.Fatalf("resolve %s: %v", e2eSourceRepo, err)
		}
		return root,
			strings.TrimSpace(os.Getenv(pfmpaths.EnvDevRepoWorkTree)),
			strings.TrimSpace(os.Getenv(pfmpaths.EnvDevRepoGitDir))
	}
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate e2e source")
	}
	root = filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "pfm", "go.mod")); err != nil {
		t.Fatalf("locate repository from e2e source: %v", err)
	}
	workTree = strings.TrimSpace(os.Getenv(pfmpaths.EnvDevRepoWorkTree))
	gitDir = strings.TrimSpace(os.Getenv(pfmpaths.EnvDevRepoGitDir))
	if workTree == "" || gitDir == "" || filepath.Clean(root) != filepath.Clean(workTree) {
		workTree, gitDir = "", ""
	}
	return root, workTree, gitDir
}

func sharedSourceRepo(t *testing.T) string {
	t.Helper()
	if e2eStageRoot == "" {
		t.Fatal("e2e stage root was not made")
	}
	root, workTree, gitDir := sourceRepoRoot(t)
	currentTag := currentE2ETag(t)
	sharedStage.once.Do(func() {
		sharedStage.path = filepath.Join(e2eStageRoot, "source")
		sharedStage.err = stageSourceRepo(sharedStage.path, "", root, workTree, gitDir, currentTag)
	})
	if sharedStage.err != nil {
		t.Fatalf("stage shared e2e source repository: %v", sharedStage.err)
	}
	return sharedStage.path
}

func prepareSourceRepo(t *testing.T, root string) string {
	t.Helper()
	workTree := strings.TrimSpace(os.Getenv(pfmpaths.EnvDevRepoWorkTree))
	gitDir := strings.TrimSpace(os.Getenv(pfmpaths.EnvDevRepoGitDir))
	if workTree == "" || gitDir == "" || filepath.Clean(root) != filepath.Clean(workTree) {
		workTree = ""
		gitDir = ""
	}
	return prepareSourceRepoWithGit(t, root, workTree, gitDir)
}

func prepareSourceRepoWithGit(t *testing.T, root, workTree, gitDir string) string {
	t.Helper()
	fixture := filepath.Join(t.TempDir(), "source")
	lender := sharedSourceRepo(t)
	if err := stageSourceRepo(fixture, lender, root, workTree, gitDir, currentE2ETag(t)); err != nil {
		t.Fatalf("stage e2e source repository: %v", err)
	}
	return fixture
}

// stageSourceRepo stages the tree under test into fixture, borrowing lender's
// git objects ("" none).
func stageSourceRepo(fixture, lender, root, workTree, gitDir, currentTag string) error {
	if err := copySourceTreeWithGit(root, fixture, workTree, gitDir); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(fixture, filepath.FromSlash(e2eFixtureSkill))); errors.Is(err, fs.ErrNotExist) {
		path := filepath.Join(fixture, filepath.FromSlash(e2eFixtureSkill))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fmt.Errorf("stage e2e fixture skill directory: %w", err)
		}
		if err := os.WriteFile(path, []byte("# E2E fixture skill\n"), 0o600); err != nil {
			return fmt.Errorf("stage e2e fixture skill: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("inspect e2e fixture skill: %w", err)
	}

	previousTag := strings.TrimSpace(os.Getenv(e2ePreviousTag))
	if previousTag == "" {
		previousTag = "v0.0.1"
	}
	if !isReleaseTag(previousTag) {
		return fmt.Errorf("invalid %s=%q: want semantic release tag", e2ePreviousTag, previousTag)
	}
	git := func(args ...string) error {
		result := runGit(fixture, args...)
		if result.err != nil {
			return fmt.Errorf(
				"source fixture git %s: %w\n%s",
				strings.Join(args, " "),
				result.err,
				strings.TrimSpace(result.stdout+result.stderr),
			)
		}
		return nil
	}
	if err := git("init", "-q"); err != nil {
		return err
	}
	if err := cheapGitObjects(fixture); err != nil {
		return err
	}
	if lender != "" {
		if err := borrowGitObjects(fixture, lender); err != nil {
			return err
		}
	}
	for _, args := range [][]string{
		{"config", "user.email", "fixture.invalid"},
		{"config", "user.name", "fixture-identity"},
		{"config", "core.hooksPath", ".githooks"},
		{"add", "-A"},
		{"add", "-f", filepath.ToSlash(e2eFixtureSkill)},
		{"commit", "-qm", "fixture previous release"},
		{"tag", previousTag},
	} {
		if err := git(args...); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(fixture, ".e2e-current-source"), []byte("current\n"), 0o600); err != nil {
		return fmt.Errorf("stage e2e current source marker: %w", err)
	}
	for _, args := range [][]string{
		{"add", ".e2e-current-source"},
		{"commit", "-qm", "fixture current source"},
		{"tag", currentTag},
		{"remote", "add", "origin", fixture},
	} {
		if err := git(args...); err != nil {
			return err
		}
	}
	return nil
}

func currentE2ETag(t *testing.T) string {
	t.Helper()
	if explicit := strings.TrimSpace(os.Getenv(e2eCurrentTag)); explicit != "" {
		if !isReleaseTag(explicit) {
			t.Fatalf("invalid %s=%q: want semantic release tag", e2eCurrentTag, explicit)
		}
		return explicit
	}
	previous := strings.TrimSpace(os.Getenv(e2ePreviousTag))
	if previous == "" {
		previous = "v0.0.1"
	}
	parts := strings.Split(strings.TrimPrefix(previous, "v"), ".")
	if len(parts) != 3 {
		t.Fatalf("derive current tag from invalid previous tag %q", previous)
	}
	patch, err := strconv.Atoi(parts[2])
	if err != nil {
		t.Fatalf("derive current tag from invalid previous tag %q: %v", previous, err)
	}
	return fmt.Sprintf("v%s.%s.%d", parts[0], parts[1], patch+1)
}

func copySourceTree(source, target string) error {
	workTree := strings.TrimSpace(os.Getenv(pfmpaths.EnvDevRepoWorkTree))
	gitDir := strings.TrimSpace(os.Getenv(pfmpaths.EnvDevRepoGitDir))
	if workTree == "" || gitDir == "" || filepath.Clean(source) != filepath.Clean(workTree) {
		metadata := fmt.Sprintf("worktree=%q git-dir=%q", workTree, gitDir)
		workTree = ""
		gitDir = ""
		if err := copySourceTreeWithGit(source, target, workTree, gitDir); err != nil {
			return fmt.Errorf("%s; fenced metadata not applicable (%s)", err, metadata)
		}
		return nil
	}
	return copySourceTreeWithGit(source, target, workTree, gitDir)
}

func copySourceTreeWithGit(source, target, workTree, gitDir string) error {
	if err := os.MkdirAll(target, 0o700); err != nil {
		return err
	}
	gitArgs := []string{
		"-c",
		"safe.directory=" + source,
		"-C",
		source,
		"ls-files",
		"--cached",
		"--others",
		"--exclude-standard",
		"-z",
		"--",
	}
	gitArgs = append(gitArgs, leftOutOfFixtures...)
	gitContext := "repository discovery"
	if workTree != "" && gitDir != "" {
		gitArgs = append([]string{"--git-dir=" + gitDir, "--work-tree=" + workTree}, gitArgs...)
		gitContext = "explicit worktree metadata"
	}
	command := exec.Command("git", gitArgs...)
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf(
			"enumerate source fixture files from %q with %s: %w: %s",
			source, gitContext, err, strings.TrimSpace(string(output)),
		)
	}
	for _, rawRelative := range bytes.Split(output, []byte{0}) {
		if len(rawRelative) == 0 {
			continue
		}
		relative := filepath.Clean(filepath.FromSlash(string(rawRelative)))
		if relative == "." || filepath.IsAbs(relative) || relative == ".." ||
			strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return fmt.Errorf("source fixture enumerated unsafe path %q", string(rawRelative))
		}
		path := filepath.Join(source, relative)
		destination := filepath.Join(target, relative)
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			// `git ls-files --cached` includes tracked paths deleted in the
			// working tree. The fixture represents the working tree, so omit them.
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect source fixture path %s: %w", relative, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			linkTarget, err := os.Readlink(path)
			if err != nil {
				return fmt.Errorf("read source fixture symlink %s: %w", relative, err)
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(path), linkTarget))
			withinSource, err := filepath.Rel(source, resolved)
			if err != nil {
				return fmt.Errorf("resolve source fixture symlink %s: %w", relative, err)
			}
			if filepath.IsAbs(linkTarget) || withinSource == ".." ||
				strings.HasPrefix(withinSource, ".."+string(filepath.Separator)) {
				return fmt.Errorf("source fixture symlink %s points outside source fixture: %s", relative, linkTarget)
			}
			if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
				return fmt.Errorf("create source fixture symlink directory %s: %w", relative, err)
			}
			if err := os.Symlink(linkTarget, destination); err != nil {
				return fmt.Errorf("copy source fixture symlink %s: %w", relative, err)
			}
			continue
		}
		if info.IsDir() {
			// The only directory ls-files names is a submodule's gitlink (or an
			// untracked nested repository): another repository, which a plain
			// clone of this one does not hold either.
			continue
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("source fixture path %s has unsupported mode %s", relative, info.Mode())
		}
		if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
			return fmt.Errorf("create source fixture directory %s: %w", relative, err)
		}
		if err := copyFile(path, destination, info.Mode().Perm()); err != nil {
			return fmt.Errorf("copy source fixture file %s: %w", relative, err)
		}
	}
	return nil
}

func runGitFixture(t *testing.T, dir string, args ...string) {
	t.Helper()
	result := runGit(dir, args...)
	if result.err != nil {
		t.Fatalf(
			"source fixture git %s: %v\n%s",
			strings.Join(args, " "),
			result.err,
			strings.TrimSpace(result.stdout+result.stderr),
		)
	}
}
