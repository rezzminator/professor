package hookentry

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

const (
	// gitGuardSettings is a project's settings file for the machine-global script.
	gitGuardSettings = ".claude/scripts/worktree.conf"
	// gitGuardScriptHelpers is the directory beside the worktree script whose
	// files an adopter's script sources as its verbs.
	gitGuardScriptHelpers = "worktree"
	// gitGuardInstallKey is the settings key whose value may start with a package manager.
	gitGuardInstallKey = "install"
	// gitGuardGitTimeout bounds the git reads that trust a script.
	gitGuardGitTimeout = 2 * time.Second
)

// gitGuardSettingsFault says why the project dir lies in may not have the
// machine-global script run in it: a settings file, or a script one of its
// lines names, that git does not track unchanged from HEAD in the main
// checkout, or a line naming a command instead of one script inside the
// project. "" for no fault, and for no project or no settings file, which the
// script itself refuses or runs on its defaults.
func gitGuardSettingsFault(dir string, git deps.Runner) string {
	root := gitGuardMainCheckout(dir)
	if root == "" {
		return ""
	}
	file := filepath.Join(root, filepath.FromSlash(gitGuardSettings))
	body, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if err != nil || !gitGuardCommitted(file, git) {
		return "git-guard: the project's settings " + file + " are not committed unchanged."
	}
	for line := range strings.Lines(string(body)) {
		key, value, _ := strings.Cut(line, "=")
		words, at := strings.Fields(value), 0
		switch strings.TrimSpace(key) {
		case "check", "ports":
		case "verb":
			at = 1
		case gitGuardInstallKey:
			// A package manager's name holds no slash; its arguments follow.
			if len(words) < 2 || !strings.Contains(words[1], "/") {
				continue
			}
			words, at = words[:2], 1
		default:
			continue
		}
		if len(words) != at+1 || !filepath.IsLocal(words[at]) {
			return "git-guard: `" + strings.TrimSpace(
				line,
			) + "` in " + file + " names no single script inside the project."
		}
		if script := filepath.Join(root, filepath.FromSlash(words[at])); !gitGuardCommitted(script, git) {
			return "git-guard: " + script + ", which " + file + " names, is not committed unchanged."
		}
	}
	return ""
}

// gitGuardMainCheckout is the main checkout of the project dir lies in, "" for
// none: a linked worktree's and a submodule's .git file names a directory
// inside the main checkout's .git.
func gitGuardMainCheckout(dir string) string {
	top := gitGuardTopLevel(dir)
	if top == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(top, ".git"))
	if err != nil {
		return top // a directory: top is the main checkout
	}
	at := gitGuardJoin(top, strings.TrimSpace(strings.TrimPrefix(string(raw), "gitdir:")))
	if root, _, inside := strings.Cut(at, "/.git/"); inside {
		return root
	}
	return top
}

// gitGuardCommitted reports a file git tracks whose content on disk is
// HEAD's. Any failure (no repo, untracked, git missing) is untrusted.
func gitGuardCommitted(abs string, git deps.Runner) bool {
	ctx, cancel := context.WithTimeout(context.Background(), clock.Bound(gitGuardGitTimeout))
	defer cancel()
	run := obs.Runner(git)
	dir, base := filepath.Dir(abs), filepath.Base(abs)
	head, err := run.Run(
		ctx,
		[]string{gitProgram, "-C", dir, "rev-parse", "--verify", "-q", "HEAD:./" + base},
		deps.RunOptions{},
	)
	if err != nil || head.ExitCode != 0 {
		return false
	}
	disk, err := run.Run(ctx, []string{gitProgram, "-C", dir, "hash-object", "--", base}, deps.RunOptions{})
	if err != nil || disk.ExitCode != 0 {
		return false
	}
	sum := strings.TrimSpace(string(head.Stdout))
	return sum != "" && sum == strings.TrimSpace(string(disk.Stdout))
}

// gitGuardScriptCommitted reports a worktree script git tracks unchanged
// from HEAD (gitGuardCommitted) whose worktree/ helper directory, when one
// sits beside it, holds no modified, staged, untracked or ignored file. Any
// failure (no repo, git missing, an unreadable directory) is uncommitted.
func gitGuardScriptCommitted(abs string, git deps.Runner) bool {
	if !gitGuardCommitted(abs, git) {
		return false
	}
	helpers := filepath.Join(filepath.Dir(abs), gitGuardScriptHelpers)
	info, err := os.Stat(helpers)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.IsDir()) {
		return true
	}
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), clock.Bound(gitGuardGitTimeout))
	defer cancel()
	status, err := obs.Runner(git).Run(ctx, []string{
		gitProgram, "-C", helpers, "status", "--porcelain", "--untracked-files=all", "--ignored", "--", ".",
	}, deps.RunOptions{})
	return err == nil && status.ExitCode == 0 && strings.TrimSpace(string(status.Stdout)) == ""
}
