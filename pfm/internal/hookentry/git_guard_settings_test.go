package hookentry

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The machine-global worktree script runs in a project whose settings, and every script they name, git tracks
// unchanged from HEAD in its main checkout, or in one without settings.
func TestGitGuardJudgesTheGlobalWorktreeScriptSettings(t *testing.T) {
	conf := func(line string) func(*testing.T, gitGuardGlobalFixture, string) {
		return func(t *testing.T, f gitGuardGlobalFixture, _ string) {
			f.write(t, filepath.Join(f.project, gitGuardSettings), line+"\n")
			gitGuardScriptGit(t, f.project, "add", ".")
			gitGuardScriptGit(t, f.project, "commit", "-q", "-m", "settings")
		}
	}
	const (
		changed   = "git-guard: {project}/%s, which {project}/.claude/scripts/worktree.conf names, is not committed unchanged."
		unsettled = "git-guard: the project's settings {project}/.claude/scripts/worktree.conf are not committed unchanged."
		notOne    = "git-guard: `%s` in {project}/.claude/scripts/worktree.conf names no single script inside the project."
	)
	runGitGuardGlobalRows(t, []gitGuardGlobalRow{
		{
			name: "a project without settings", command: gitGuardGlobalRun + " commit -m x -- a", allow: true,
			prepare: func(t *testing.T, f gitGuardGlobalFixture, _ string) {
				if err := os.Remove(filepath.Join(f.project, gitGuardSettings)); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:    "a worktree's own edit of the settings",
			command: gitGuardGlobalRun + " land x",
			cwd:     "{project}/.worktrees/x",
			allow:   true,
			prepare: func(t *testing.T, f gitGuardGlobalFixture, _ string) {
				tree := filepath.Join(f.project, ".worktrees", "x")
				f.write(t, filepath.Join(tree, ".git"), "gitdir: "+f.project+"/.git/worktrees/x\n")
				f.write(t, filepath.Join(tree, gitGuardSettings), "check = rm -rf\n")
			},
		},
		{
			name:    "settings edited",
			command: gitGuardGlobalRun + " commit -m x -- a",
			prepare: gitGuardGlobalEdit("{project}/.claude/scripts/worktree.conf"),
			note:    unsettled,
		},
		{
			name: "settings untracked", command: gitGuardGlobalRun + " list", cwd: "{other}",
			note: strings.ReplaceAll(unsettled, "{project}", "{other}"),
			prepare: func(t *testing.T, f gitGuardGlobalFixture, other string) {
				f.write(t, filepath.Join(other, "a"), "a")
				gitGuardScriptGit(t, other, "init", "-q")
				gitGuardScriptGit(t, other, "add", ".")
				gitGuardScriptGit(t, other, "commit", "-q", "-m", "probe")
				f.write(t, filepath.Join(other, gitGuardSettings), "main-branch = main\n")
			},
		},
		{
			name:    "the project's settings edited, run from its worktree",
			command: gitGuardGlobalRun + " land x",
			note:    unsettled,
			cwd:     "{project}/.worktrees/x",
			prepare: func(t *testing.T, f gitGuardGlobalFixture, _ string) {
				f.write(
					t,
					filepath.Join(f.project, ".worktrees", "x", ".git"),
					"gitdir: "+f.project+"/.git/worktrees/x\n",
				)
				f.write(t, filepath.Join(f.project, gitGuardSettings), "check = tools/other.sh\n")
			},
		},
		{
			name:    "the check edited",
			command: gitGuardGlobalRun + " commit -m x -- a",
			prepare: gitGuardGlobalEdit("{project}/tools/check.sh"),
			note:    fmt.Sprintf(changed, "tools/check.sh"),
		},
		{
			name:    "the port script edited",
			command: gitGuardGlobalRun + " create x",
			prepare: gitGuardGlobalEdit("{project}/tools/ports.sh"),
			note:    fmt.Sprintf(changed, "tools/ports.sh"),
		},
		{
			name:    "a verb's script edited",
			command: gitGuardGlobalRun + " prove",
			prepare: gitGuardGlobalEdit("{project}/tools/prove.sh"),
			note:    fmt.Sprintf(changed, "tools/prove.sh"),
		},
		{
			name:    "an install script edited",
			command: gitGuardGlobalRun + " create x",
			prepare: gitGuardGlobalEdit("{project}/tools/install.sh"),
			note:    fmt.Sprintf(changed, "tools/install.sh"),
		},
		{
			name:    "a check that is not there",
			command: gitGuardGlobalRun + " list",
			prepare: conf("check = tools/none.sh"),
			note:    fmt.Sprintf(changed, "tools/none.sh"),
		},
		{
			name:    "a check that is a command line",
			command: gitGuardGlobalRun + " list",
			prepare: conf("check = tools/check.sh --fast"),
			note:    fmt.Sprintf(notOne, "check = tools/check.sh --fast"),
		},
		{
			name:    "a check outside the project",
			command: gitGuardGlobalRun + " list",
			prepare: conf("check = ../check.sh"),
			note:    fmt.Sprintf(notOne, "check = ../check.sh"),
		},
		{
			name:    "a check without a script",
			command: gitGuardGlobalRun + " list",
			prepare: conf("check ="),
			note:    fmt.Sprintf(notOne, "check ="),
		},
		{
			name:    "a verb with arguments",
			command: gitGuardGlobalRun + " p",
			prepare: conf("verb = p tools/prove.sh -x"),
			note:    fmt.Sprintf(notOne, "verb = p tools/prove.sh -x"),
		},
		{
			name:    "an install by a host's program",
			command: gitGuardGlobalRun + " create x",
			prepare: conf("install = . /bin/sh -c x"),
			note:    fmt.Sprintf(notOne, "install = . /bin/sh -c x"),
		},
	})
}
