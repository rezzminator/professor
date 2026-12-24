package hookentry

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// gitGuardGlobalRun is the machine-global script as a chat writes it.
const gitGuardGlobalRun = "~/.claude/scripts/worktree.sh"

// gitGuardGlobalFixture is a home whose recorded clone holds the machine-global worktree script, linked into the
// Claude store and shared by a second account's config directory, and a project whose settings name one script
// per kind of line, everything committed.
type gitGuardGlobalFixture struct{ home, clone, project string }

// gitGuardGlobalSettings names one script on each line that takes one.
const gitGuardGlobalSettings = "main-branch = main\ncheck = tools/check.sh\nports = tools/ports.sh\n" +
	"verb = prove tools/prove.sh\ninstall = . npm ci --prefix web/app\ninstall = web tools/install.sh\n"

func gitGuardGlobalWorld(t *testing.T) gitGuardGlobalFixture {
	t.Helper()
	f := gitGuardGlobalFixture{home: t.TempDir(), clone: t.TempDir(), project: t.TempDir()}
	t.Setenv("HOME", f.home)
	if err := paths.WriteSourceRepoMarker(f.home, f.clone); err != nil {
		t.Fatal(err)
	}
	f.write(t, filepath.Join(f.source(), "worktree.sh"), "#!/bin/sh\n")
	f.write(t, filepath.Join(f.project, gitGuardSettings), gitGuardGlobalSettings)
	for _, name := range []string{"check", "ports", "prove", "install"} {
		f.write(t, filepath.Join(f.project, "tools", name+".sh"), "#!/bin/sh\n")
	}
	for _, repo := range []string{f.clone, f.project} {
		gitGuardScriptGit(t, repo, "init", "-q")
		gitGuardScriptGit(t, repo, "add", ".")
		gitGuardScriptGit(t, repo, "commit", "-q", "-m", "probe")
	}
	f.link(t, filepath.Join(f.source(), "worktree.sh"), f.installed())
	f.link(t, filepath.Join(f.home, ".claude", "scripts"), filepath.Join(f.home, "second", "scripts"))
	return f
}

func (f gitGuardGlobalFixture) source() string {
	return filepath.Join(f.clone, "templates", "global", "scripts")
}

func (f gitGuardGlobalFixture) installed() string { return filepath.Join(f.home, gitGuardWorktreeSh) }

func (gitGuardGlobalFixture) write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := testjail.WriteExecutableNeverRun(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (gitGuardGlobalFixture) link(t *testing.T, target, at string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(at), 0o755), os.RemoveAll(at), os.Symlink(target, at)); err != nil {
		t.Fatal(err)
	}
}

// gitGuardGlobalRow is one command judged in a fresh gitGuardGlobalWorld. In its command, cwd and note {home}, {clone},
// {source}, {project} and {other}, a directory outside the clone and the project, are the fixture's; blocked, when set,
// is the part the reason names instead of the whole command, hintAt the directory its worktree hint is about instead
// of cwd.
type gitGuardGlobalRow struct {
	name, command, cwd, agentType, blocked, note, hintAt string
	prepare                                              func(*testing.T, gitGuardGlobalFixture, string)
	allow                                                bool
}

// gitGuardGlobalEdit rewrites the file a row names by the fixture's directories.
func gitGuardGlobalEdit(at string) func(*testing.T, gitGuardGlobalFixture, string) {
	return func(t *testing.T, f gitGuardGlobalFixture, other string) {
		at := strings.NewReplacer("{source}", f.source(), "{project}", f.project, "{other}", other).Replace(at)
		f.write(t, at, "#!/bin/sh\ngit push\n")
	}
}

func runGitGuardGlobalRows(t *testing.T, rows []gitGuardGlobalRow) {
	t.Helper()
	for i := range rows {
		row := &rows[i]
		t.Run(row.name, func(t *testing.T) {
			f, other := gitGuardGlobalWorld(t), t.TempDir()
			fill := strings.NewReplacer(
				"{home}",
				f.home,
				"{clone}",
				f.clone,
				"{source}",
				f.source(),
				"{project}",
				f.project,
				"{other}",
				other,
			)
			if row.prepare != nil {
				row.prepare(t, f, other)
			}
			command, cwd := fill.Replace(row.command), fill.Replace(cmp.Or(row.cwd, "{project}"))
			code, stdout, stderr := runGitGuard(t, gitGuardPayload(t, "Bash", command, cwd, row.agentType))
			if code != 0 || stderr != "" {
				t.Fatalf("code=%d stdout=%q stderr=%q, want a silent successful hook", code, stdout, stderr)
			}
			if row.allow {
				if stdout != "" {
					t.Fatalf("stdout=%q, want allowed with no output", stdout)
				}
				return
			}
			want := "git-guard blocked `" + cmp.Or(
				fill.Replace(row.blocked),
				command,
			) + "`.\n" + gitGuardOnlyGitter + "\n" +
				gitGuardWorktreeHint(
					cmp.Or(fill.Replace(row.hintAt), cwd),
					f.home,
				)
			if row.note != "" {
				want += "\n" + fill.Replace(row.note)
			}
			if reason := gitGuardDenyReason(t, stdout); reason != want {
				t.Fatalf("reason=%q, want %q", reason, want)
			}
		})
	}
}

// The machine-global worktree script is the main chat's alone, only through the link pfm install made, while
// the clone holds its source unchanged from HEAD and nothing beside it in the command could change it.
func TestGitGuardMainChatRunsTheGlobalWorktreeScript(t *testing.T) {
	const (
		astray = "git-guard: {home}/.claude/scripts/worktree.sh does not lead to the recorded Professor clone's script;" +
			" pfm install links it."
		whichHome = "git-guard cannot tell which home the command means: run the script by its absolute path."
		apart     = "git-guard does not run the worktree script in one command with `%s`, which could change it: run them apart."
	)
	runGitGuardGlobalRows(t, []gitGuardGlobalRow{
		{name: "tilde", command: gitGuardGlobalRun + " land x", allow: true},
		{name: "home variable under bash", command: `bash "$HOME/.claude/scripts/worktree.sh" create x`, allow: true},
		{
			name:    "absolute path, a project's verb",
			command: "{home}/.claude/scripts/worktree.sh prove --all",
			allow:   true,
		},
		{name: "another account's config directory", command: "{home}/second/scripts/worktree.sh list", allow: true},
		{
			name:    "after a cd into the project",
			command: "cd {project} && " + gitGuardGlobalRun + " commit -m x -- a",
			cwd:     "{other}",
			allow:   true,
		},
		{
			name:    "beside commands that only read",
			command: "cat " + gitGuardGlobalRun + "; " + gitGuardGlobalRun + " list; ls scripts",
			allow:   true,
		},
		{
			name:    "a commit naming a worktree.sh",
			command: gitGuardGlobalRun + " commit -m x -- .claude/scripts/worktree.sh",
			allow:   true,
		},
		{name: "outside any project", command: gitGuardGlobalRun + " list", cwd: "{other}", allow: true},
		{name: "gitter", command: gitGuardGlobalRun + " land x", agentType: gitGuardExemptAgent, allow: true},

		{name: "sub-agent", command: gitGuardGlobalRun + " land x", agentType: gitGuardExecutor},
		{
			name:      "sub-agent under a wrapper",
			command:   "env bash " + gitGuardGlobalRun + " list",
			agentType: gitGuardExecutor,
			blocked:   "bash " + gitGuardGlobalRun + " list",
		},
		{name: "sub-agent running the source", command: "{source}/worktree.sh land x", agentType: gitGuardExecutor},
		{
			name: "sub-agent from the script's directory", command: "cd ~/.claude/scripts && ./worktree.sh list",
			agentType: gitGuardExecutor, blocked: "./worktree.sh list", hintAt: "{home}/.claude/scripts",
		},
		{
			name: "sub-agent through a link of another name", command: "{other}/wt land x", agentType: gitGuardExecutor,
			prepare: func(t *testing.T, f gitGuardGlobalFixture, other string) {
				f.link(t, filepath.Join(f.source(), "worktree.sh"), filepath.Join(other, "wt"))
			},
		},
		{
			name:    "the source edited",
			command: gitGuardGlobalRun + " land x",
			prepare: gitGuardGlobalEdit("{source}/worktree.sh"),
			note:    "git-guard: {source}/worktree.sh is not committed unchanged in its clone.",
		},
		{
			name:    "a helper file beside the source",
			command: gitGuardGlobalRun + " land x",
			prepare: gitGuardGlobalEdit("{source}/worktree/extra.sh"),
			note:    "git-guard: {source}/worktree.sh is not committed unchanged in its clone.",
		},
		{
			name:    "the link repointed to another repository's committed script",
			command: gitGuardGlobalRun + " land x",
			note:    astray,
			prepare: func(t *testing.T, f gitGuardGlobalFixture, _ string) {
				f.link(t, filepath.Join(gitGuardScriptRepo(t, true, false, false), gitGuardWorktreeSh), f.installed())
			},
		},
		{
			name: "the link replaced by a file of the same bytes", command: gitGuardGlobalRun + " land x", note: astray,
			prepare: func(t *testing.T, f gitGuardGlobalFixture, _ string) {
				if err := os.Remove(f.installed()); err != nil {
					t.Fatal(err)
				}
				f.write(t, f.installed(), "#!/bin/sh\n")
			},
		},
		{
			name: "the scripts directory replaced", command: gitGuardGlobalRun + " land x", note: astray,
			prepare: func(t *testing.T, f gitGuardGlobalFixture, other string) {
				f.write(t, filepath.Join(other, "worktree.sh"), "#!/bin/sh\n")
				f.link(t, other, filepath.Dir(f.installed()))
			},
		},
		{
			name:    "no link",
			command: gitGuardGlobalRun + " land x",
			note:    astray,
			prepare: func(t *testing.T, f gitGuardGlobalFixture, _ string) {
				if err := os.Remove(f.installed()); err != nil {
					t.Fatal(err)
				}
			},
		},
		{name: "the source itself", command: "{source}/worktree.sh land x"},
		{
			name:    "the source in a flight's worktree",
			command: "{clone}/.worktrees/f/templates/global/scripts/worktree.sh land x",
		},
		{
			name:    "a link to the source elsewhere",
			command: "{other}/wt land x",
			prepare: func(t *testing.T, f gitGuardGlobalFixture, other string) {
				f.link(t, filepath.Join(f.source(), "worktree.sh"), filepath.Join(other, "wt"))
			},
		},
		{
			name:    "a look-alike path",
			command: "{other}/scripts/worktree.sh land x",
			prepare: gitGuardGlobalEdit("{other}/scripts/worktree.sh"),
		},
		{
			name:    "a look-alike .claude path",
			command: "bash {other}/.claude/scripts/worktree.sh",
			prepare: gitGuardGlobalEdit("{other}/.claude/scripts/worktree.sh"),
		},
		{name: "a path through ..", command: "{home}/.claude/scripts/../scripts/worktree.sh list"},
		{
			name:    "an unknown cd",
			command: "cd $D && " + gitGuardGlobalRun + " land x",
			blocked: gitGuardGlobalRun + " land x",
			note:    "git-guard cannot follow `cd $D` to the project the worktree script would run in: use a literal absolute path there.",
		},
		{
			name:    "another home",
			command: "export HOME={other}; " + gitGuardGlobalRun + " list",
			blocked: gitGuardGlobalRun + " list",
			note:    whichHome,
		},
		{
			name:    "another home, assigned alone",
			command: "HOME={other}; " + gitGuardGlobalRun + " list",
			blocked: gitGuardGlobalRun + " list",
			note:    whichHome,
		},
		{
			name:    "a quoted tilde",
			command: `"~/.claude/scripts/worktree.sh" list`,
			blocked: gitGuardGlobalRun + " list",
			note:    whichHome,
		},
		{
			name:    "the link repointed in the same command",
			command: "ln -sfn /x ~/.claude/scripts/worktree.sh; " + gitGuardGlobalRun + " list",
			blocked: gitGuardGlobalRun + " list",
			note:    fmt.Sprintf(apart, "ln -sfn /x ~/.claude/scripts/worktree.sh"),
		},
		{
			name:    "the source written in the same command",
			command: "echo x > {source}/worktree.sh; " + gitGuardGlobalRun + " list",
			blocked: gitGuardGlobalRun + " list",
			note:    fmt.Sprintf(apart, "echo x"),
		},
		{
			name:    "the directory moved in the same command",
			command: "mv /x/scripts/ ~/.claude; " + gitGuardGlobalRun + " list",
			blocked: gitGuardGlobalRun + " list",
			note:    fmt.Sprintf(apart, "mv /x/scripts/ ~/.claude"),
		},
	})
	f := gitGuardGlobalWorld(t)
	for dir, want := range map[string]string{
		f.project: "worktrees go through " + f.installed() + " — the main chat's alone, run while git tracks it in the Professor" +
			" clone, and this project's .claude/scripts/worktree.conf, unchanged from HEAD; every other caller goes to gitter.",
		f.home: gitGuardNoSetupHint,
	} {
		if got := gitGuardWorktreeHint(dir, f.home); got != want {
			t.Errorf("gitGuardWorktreeHint(%s) = %q, want %q", dir, got, want)
		}
	}
}
