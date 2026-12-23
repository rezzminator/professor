// Package gitroot resolves the repository a directory belongs to by reading
// .git files only and never runs the git binary. RepoRoot, Project and
// MainCheckout map a subdirectory or a linked worktree to its main checkout,
// an unreadable file being a fallback to the next rule, never an error;
// Checkout names the checkout itself and reports what it could not read.
package gitroot

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// worktreesSegment is the conventional home of linked worktrees inside a
// repository; a removed worktree's path still names its repo through it.
const worktreesSegment = string(filepath.Separator) + ".worktrees" + string(filepath.Separator)

// RepoRoot is the main checkout of the repository holding dir: the first
// ancestor with a .git directory, or, for a .git file (a linked worktree), the
// checkout its commondir names. A directory outside any repository returns
// unchanged. A dir that no longer exists (a removed worktree, an old
// transcript's cwd) maps to the path before its /.worktrees/ segment, or
// returns unchanged. A relative dir returns unchanged: it names no place.
func RepoRoot(dir string) string {
	if !filepath.IsAbs(dir) {
		return dir
	}
	dir = filepath.Clean(dir)
	if _, err := os.Stat(dir); err != nil {
		if index := strings.Index(dir+string(filepath.Separator), worktreesSegment); index > 0 {
			return dir[:index]
		}
		return dir
	}
	for current := dir; ; {
		info, err := os.Lstat(filepath.Join(current, ".git"))
		switch {
		case err == nil && info.IsDir():
			return current
		case err == nil && info.Mode().IsRegular():
			if main, ok := MainCheckout(current); ok {
				return main
			}
			return current
		}
		parent := filepath.Dir(current)
		if parent == current {
			return dir
		}
		current = parent
	}
}

// Checkout is the top of the checkout holding dir, a linked worktree's or a
// submodule's own, symlinks resolved; "" outside any repository. A .git
// directory without a HEAD is no repository, as git reads it.
func Checkout(dir string) (string, error) {
	current, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	for {
		dotGit := filepath.Join(current, ".git")
		info, err := os.Stat(dotGit)
		if err == nil && info.IsDir() {
			_, err = os.Lstat(filepath.Join(dotGit, "HEAD"))
		}
		if err == nil {
			return current, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", nil
		}
		current = parent
	}
}

// Project returns the repository root and the picker's project label for dir.
func Project(dir string) (root, name string) {
	root = RepoRoot(dir)
	trimmed := strings.TrimRight(root, string(filepath.Separator))
	name = filepath.Base(trimmed)
	if name == "." || name == ".." || name == "" {
		name = "?"
	}
	return root, name
}

// MainCheckout maps a linked worktree root (a directory whose .git is a file)
// to its repository's main checkout: the .git file's gitdir, that gitdir's
// commondir, and the common dir's parent. ok is false when root is not a
// linked worktree or any of those files cannot be read.
func MainCheckout(root string) (main string, ok bool) {
	raw, err := os.ReadFile(filepath.Join(root, ".git"))
	if err != nil {
		return "", false
	}
	gitdir, found := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir: ")
	if !found {
		return "", false
	}
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(root, gitdir)
	}
	common, err := os.ReadFile(filepath.Join(gitdir, "commondir"))
	if err != nil {
		return "", false
	}
	commonDir := strings.TrimSpace(string(common))
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(gitdir, commonDir)
	}
	return filepath.Dir(filepath.Clean(commonDir)), true
}
