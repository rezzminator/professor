package statusline

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/gitroot"
	"github.com/rezzminator/professor/pfm/internal/statusline/source"
)

// gitSourceName is the source daemon's git source; its key is a checkout's top.
const gitSourceName = pfmconfig.StatuslineSourceGit

// gitStatus is the git source's value: the branch (a detached HEAD's short
// commit) and how many files are staged and modified.
type gitStatus struct {
	Branch   string `json:"branch"`
	Staged   int    `json:"staged"`
	Modified int    `json:"modified"`
}

// gitSource reads a checkout with one git exec. --ignore-submodules=dirty
// keeps git from running a status inside every submodule: a submodule counts
// once its commit moved, not for edits inside it.
func gitSource(runner CommandRunner) source.Source {
	return source.Source{
		Name: gitSourceName, TTL: 5 * time.Second, Timeout: 2 * time.Second,
		Fetch: func(ctx context.Context, top string) (any, error) {
			output, err := runner.Output(ctx, "git", "-C", top, "--no-optional-locks", "status",
				"--porcelain=v2", "--branch", "--untracked-files=no", "--ignore-submodules=dirty")
			if err != nil && strings.Contains(err.Error(), "this operation must be run in a work tree") {
				return gitStatus{}, nil // a bare repository's directory: no branch, drawn as nothing
			}
			if err != nil {
				return nil, err
			}
			return parseGitStatus(string(output))
		},
	}
}

// parseGitStatus reads `git status --porcelain=v2 --branch`: a changed entry
// (1 ordinary, 2 renamed or copied, u unmerged) carries XY, the staged and the
// modified state, each `.` when unchanged.
func parseGitStatus(output string) (gitStatus, error) {
	status := gitStatus{}
	commit := ""
	for line := range strings.Lines(output) {
		line = strings.TrimSuffix(line, "\n")
		kind, rest, _ := strings.Cut(line, " ")
		switch kind {
		case "#":
			if head, found := strings.CutPrefix(rest, "branch.head "); found {
				status.Branch = head
			} else if oid, found := strings.CutPrefix(rest, "branch.oid "); found {
				commit = oid
			}
		case "1", "2", "u":
			if len(rest) < 3 || rest[2] != ' ' {
				return gitStatus{}, fmt.Errorf("unreadable status line %q", line)
			}
			if rest[0] != '.' {
				status.Staged++
			}
			if rest[1] != '.' {
				status.Modified++
			}
		case "?", "!":
		default:
			return gitStatus{}, fmt.Errorf("unreadable status line %q", line)
		}
	}
	if status.Branch == "(detached)" {
		status.Branch = commit[:min(len(commit), 7)]
	}
	if status.Branch == "" {
		return gitStatus{}, errors.New("status names no branch")
	}
	return status, nil
}

// gitState is a directory's git segment: its status, stale while the source
// fails, or mark, drawn in its place; the zero state is no repository, drawn
// as nothing.
type gitState struct {
	gitStatus
	stale bool
	mark  string
}

// gitSegment asks the source daemon for the checkout holding directory. It
// runs no process and waits on no fetch; outside a repository it asks nothing.
func gitSegment(runtime Runtime, directory, sessionID string) gitState {
	if directory == "" || runtime.Source == nil {
		return gitState{}
	}
	unread := gitState{mark: cWarn + "git!" + reset}
	top, err := gitroot.Checkout(directory)
	if errors.Is(err, fs.ErrNotExist) { // a deleted directory stays deleted: said once, drawn every time
		if saidOnce(runtime, "git", sessionID, directory) {
			fmt.Fprintf(runtime.Warn, "statusline: git %s: %v\n", directory, err)
		}
		return gitState{mark: cWarn + "dir gone" + reset}
	}
	if err != nil {
		fmt.Fprintf(runtime.Warn, "statusline: git %s: %v\n", directory, err)
		return unread
	}
	if top == "" {
		return gitState{}
	}
	answer, err := runtime.Source(gitSourceName, top)
	if err != nil { // told once by the reader
		return gitState{mark: cWarn + "🌿 source daemon down" + reset}
	}
	state := gitState{stale: answer.Error != ""}
	good, err := answer.Decode(&state.gitStatus)
	switch {
	case err != nil:
		fmt.Fprintf(runtime.Warn, "statusline: git %s: decode the source's value: %v\n", top, err)
		return unread
	case good:
		return state
	case answer.Error != "": // told once by the daemon
		return unread
	default: // the first fetch is still running
		return gitState{mark: dim + "🌿 …" + reset}
	}
}

// text is the git segment, 🌿 branch +staged ~modified, its branch cut to
// cells with … (whole at 0), "" for no repository.
func (state gitState) text(cells int) string {
	if state.mark != "" || state.Branch == "" {
		return state.mark
	}
	color, suffix := green, ""
	if state.Staged > 0 {
		suffix += fmt.Sprintf(" %s+%d", green, state.Staged)
		color = yellow
	}
	if state.Modified > 0 {
		suffix += fmt.Sprintf(" %s~%d", yellow, state.Modified)
		color = yellow
	}
	if state.stale {
		suffix += " " + cWarn + "stale"
	}
	return color + "🌿 " + cutName(state.Branch, cells) + suffix + reset
}
