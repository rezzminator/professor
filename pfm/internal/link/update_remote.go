package link

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// Update states: how the remote side's update ended without an error.
const (
	StateUpdated  = "updated"
	StateDirty    = "dirty"
	StateUnpushed = "unpushed"
)

// UpdateResult is the answer to VerbUpdate: the state, the commit the clone now sits at for
// StateUpdated, the changed-file count for StateDirty.
type UpdateResult struct {
	State  string `json:"state"`
	Commit string `json:"commit,omitempty"`
	Files  int    `json:"files,omitempty"`
}

// SkipLinksFlag is the install flag that keeps an install from updating its own links: the remote
// update passes it, so two machines linked to each other never update each other in a loop.
const SkipLinksFlag = "--skip-links"

// gitCommand is the git every clone step runs.
const gitCommand = "git"

var commitPattern = lazyregexp.MustCompile(`^[0-9a-f]{40}$`)

// Updater moves this machine's Professor clone to a commit and reinstalls: the remote side of
// VerbUpdate. Runner is the exec seam (git, make and pfm all run through it).
type Updater struct {
	Runner deps.Runner
	// Repo is the clone this machine's pfm was installed from.
	Repo string
	// PFM is this machine's own pfm binary, the one that runs the install after the rebuild.
	PFM string
}

// Update refuses (StateDirty, StateUnpushed) rather than overwrite work or follow a commit origin
// lacks; else it checks commit out (fast-forwarding the current branch when commit descends from
// it and the branch's upstream holds it, else a detached checkout, which loses no branch), updates the submodules, rebuilds pfm with
// `make -C pfm host-install` and runs `pfm install --yes --skip-links`.
func (u Updater) Update(ctx context.Context, commit string) (UpdateResult, error) {
	if !commitPattern.MatchString(commit) {
		return UpdateResult{}, fmt.Errorf("commit %q is not a full 40-hex sha", commit)
	}
	if u.Repo == "" {
		return UpdateResult{}, fmt.Errorf(
			"no Professor clone found: PFM_SOURCE_REPO and the install's source-repo marker name none",
		)
	}
	// --ignore-submodules=none: .gitmodules sets ignore = dirty, which would hide work inside a plugin.
	status, err := u.run(ctx, false, gitCommand, "-C", u.Repo, "status", "--porcelain", "--ignore-submodules=none")
	if err != nil {
		return UpdateResult{}, err
	}
	if files := len(nonEmptyLines(status)); files > 0 {
		return UpdateResult{State: StateDirty, Files: files}, nil
	}
	if _, err := u.run(ctx, false, gitCommand, "-C", u.Repo, "fetch", "origin"); err != nil {
		return UpdateResult{}, err
	}
	onOrigin, err := u.onOrigin(ctx, commit)
	if err != nil {
		return UpdateResult{}, err
	}
	if !onOrigin {
		return UpdateResult{State: StateUnpushed, Commit: commit}, nil
	}
	if err := u.checkout(ctx, commit); err != nil {
		return UpdateResult{}, err
	}
	for _, argv := range [][]string{
		{gitCommand, "-C", u.Repo, "submodule", "update", "--init", "--recursive"},
		{"make", "-C", "pfm", "host-install"},
		{u.PFM, "install", "--yes", SkipLinksFlag},
	} {
		if _, err := u.run(ctx, argv[0] != gitCommand, argv...); err != nil {
			return UpdateResult{}, err
		}
	}
	return UpdateResult{State: StateUpdated, Commit: commit}, nil
}

// onOrigin is whether an origin branch holds commit after the fetch; a commit the clone does not
// have is not on origin, any other git failure is an error.
func (u Updater) onOrigin(ctx context.Context, commit string) (bool, error) {
	known, err := u.exitsZero(ctx, gitCommand, "-C", u.Repo, "cat-file", "-e", commit+"^{commit}")
	if err != nil || !known {
		return false, err
	}
	result, err := u.Runner.Run(
		ctx,
		[]string{gitCommand, "-C", u.Repo, "branch", "-r", "--list", "origin/*", "--contains", commit},
		deps.RunOptions{},
	)
	if err != nil {
		return false, fmt.Errorf("git branch --contains: %w", err)
	}
	if result.ExitCode != 0 {
		return false, fmt.Errorf(
			"git branch --contains %s exited %d: %s", commit, result.ExitCode, lastOutputLine(string(result.Stderr)),
		)
	}
	return len(nonEmptyLines(string(result.Stdout))) > 0, nil
}

func (u Updater) checkout(ctx context.Context, commit string) error {
	head, err := u.run(ctx, false, gitCommand, "-C", u.Repo, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if strings.TrimSpace(head) == commit {
		return nil
	}
	onBranch, err := u.exitsZero(ctx, gitCommand, "-C", u.Repo, "symbolic-ref", "-q", "HEAD")
	if err != nil {
		return err
	}
	if onBranch {
		fastForward, err := u.exitsZero(ctx, gitCommand, "-C", u.Repo, "merge-base", "--is-ancestor", "HEAD", commit)
		if err != nil {
			return err
		}
		if fastForward {
			// Only a branch whose own upstream holds commit moves; any other branch stays put.
			fastForward, err = u.exitsZero(
				ctx,
				gitCommand,
				"-C",
				u.Repo,
				"merge-base",
				"--is-ancestor",
				commit,
				"@{upstream}",
			)
			if err != nil {
				return err
			}
		}
		if fastForward {
			_, err = u.run(ctx, false, gitCommand, "-C", u.Repo, "merge", "--ff-only", commit)
			return err
		}
	}
	_, err = u.run(ctx, false, gitCommand, "-C", u.Repo, "checkout", "--detach", commit)
	return err
}

func (u Updater) exitsZero(ctx context.Context, argv ...string) (bool, error) {
	result, err := u.Runner.Run(ctx, argv, deps.RunOptions{})
	if err != nil {
		return false, fmt.Errorf("%s: %w", argv[1:], err)
	}
	return result.ExitCode == 0, nil
}

// run runs argv in the clone (a build and an install in their own session, so a dropped ssh
// connection cannot kill them half way) and returns stdout; a non-zero exit is an error naming
// the command and the last line it printed.
func (u Updater) run(ctx context.Context, detached bool, argv ...string) (string, error) {
	result, err := u.Runner.Run(ctx, argv, deps.RunOptions{Dir: u.Repo, Setsid: detached, OutputLimit: outputLimit})
	if err != nil {
		return "", fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
	}
	if result.ExitCode != 0 {
		detail := lastOutputLine(string(result.Stderr))
		if detail == "" {
			detail = lastOutputLine(string(result.Stdout))
		}
		return "", fmt.Errorf("%s exited %s: %s", strings.Join(argv, " "), strconv.Itoa(result.ExitCode), detail)
	}
	return string(result.Stdout), nil
}

func nonEmptyLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return lines
}
