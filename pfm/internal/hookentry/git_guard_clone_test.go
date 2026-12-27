package hookentry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGitGuardClone holds both guards to one verdict on `git clone`: allowed for every caller into a folder
// outside every git repository, else refused with the reason and the way out. In a row, {repo} is a checkout,
// {bare} a bare repository, {out} a folder outside both, {link} a symlink in {out} to a folder inside {repo},
// {dangling} a symlink to nothing, {husk} a folder
// whose .git is an empty directory, which git reads as no repository, {wt} a worktree whose .git is a file, which
// cannot be read as a directory, and {home} the home.
func TestGitGuardClone(t *testing.T) {
	f := engineGuardFixture(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, bare, out := filepath.Join(root, "repo"), filepath.Join(root, "bare.git"), filepath.Join(root, "out")
	link, dangling, husk := filepath.Join(out, "link"), filepath.Join(out, "dangling"), filepath.Join(out, "husk")
	worktree := filepath.Join(out, "wt")
	for _, dir := range []string{
		filepath.Join(repo, ".git"), filepath.Join(repo, "sub"), filepath.Join(bare, "objects"), out,
		filepath.Join(husk, ".git"), filepath.Join(repo, "husk", ".git"), worktree,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, gitDir := range []string{bare, filepath.Join(repo, ".git")} {
		if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for from, to := range map[string]string{link: filepath.Join(repo, "sub"), dangling: filepath.Join(repo, "gone")} {
		if err := os.Symlink(to, from); err != nil {
			t.Fatal(err)
		}
	}
	fill := strings.NewReplacer(
		"{repo}", repo, "{bare}", bare, "{out}", out, "{link}", link, "{dangling}", dangling, "{home}", f.home,
		"{husk}", husk, "{wt}", worktree,
	).Replace

	const wayOut = " Clone into a new folder outside every git repository (the scratch or temp directory), with the" +
		" URL and the folder written literally and no other option: `git clone --depth 1 <url> <temp directory>/<folder>`."
	inRepo := func(dest string) string {
		return "its destination " + dest + " lies inside the git repository {repo}"
	}
	unread := func(dest string) string { return "its destination `" + dest + "` cannot be read from the command" }
	option := func(word string) string {
		return "the option `" + word + "` can run code or write outside the new folder"
	}
	const url = "https://github.com/x/y.git"

	for _, test := range []struct {
		name, cwd, command string
		// why is the refusal's reason, "" for allowed; part the blocked part as the reason quotes it.
		why, part string
	}{
		{name: "absolute destination from a repository", cwd: "{repo}", command: "git clone " + url + " {out}/c"},
		{name: "beside an empty .git", cwd: "{repo}", command: "git clone " + url + " {husk}/c"},
		{
			name: "past an empty .git inside a repository", cwd: "{out}", command: "git clone " + url + " {repo}/husk/c",
			why: inRepo("{repo}/husk/c"),
		},
		{
			name: "a .git that is no directory", cwd: "{out}", command: "git clone " + url + " {wt}/c",
			why: "its destination {wt}/c lies inside the git repository {wt}",
		},
		{name: "no submodules", cwd: "{out}", command: "git clone --no-recurse-submodules " + url},
		{name: "default destination outside", cwd: "{out}", command: "git clone " + url},
		{name: "default destination inside", cwd: "{repo}", command: "git clone " + url, why: inRepo("{repo}/y")},
		{
			name: "default bare destination inside", cwd: "{repo}", command: "git clone --bare https://h/x/y/",
			why: inRepo("{repo}/y.git"),
		},
		{
			name: "default destination of an scp source", cwd: "{repo}", command: "git clone git@h:y.git",
			why: inRepo("{repo}/y"),
		},
		{name: "home subfolder", cwd: "{repo}", command: "git clone " + url + " ~/src/y"},
		{name: "home variable", cwd: "{repo}", command: "git clone " + url + " $HOME/src/y"},
		{
			name: "quoted tilde", cwd: "{repo}", command: "git clone " + url + " '~/y'",
			why: unread("~/y"), part: "git clone " + url + " ~/y",
		},
		{
			name: "the literal variable shape", cwd: "{repo}",
			command: "S=/work; mkdir -p $S/hc; git clone -q --depth 1 " + url +
				" $S/hc/repo; cd $S/hc/repo && git rev-parse HEAD",
		},
		{
			name: "every harmless option", cwd: "{repo}",
			command: "git -C {out} --no-pager clone -qv -b main --depth=1 -o up -j 4 --single-branch --no-tags" +
				" --filter blob:none --recurse-submodules --no-checkout -- " + url + " c",
		},
		{name: "relative after cd out", cwd: "{repo}", command: "cd {out} && git clone " + url + " c"},
		{
			name: "relative after cd in", cwd: "{out}", command: "cd {repo}; git clone " + url + " c",
			why: inRepo("{repo}/c"), part: "git clone " + url + " c",
		},
		{
			name: "relative after a subshell cd", cwd: "{repo}", command: "(cd {out}); git clone " + url + " c",
			why: unread("c"), part: "git clone " + url + " c",
		},
		{
			name: "absolute after a subshell cd", cwd: "{repo}",
			command: "(cd {out}); git clone " + url + " {out}/c",
		},
		{
			name: "relative under env chdir", cwd: "{out}", command: "env -C {repo} git clone " + url + " c",
			why: unread("c"), part: "git clone " + url + " c",
		},
		{
			name: "relative under -C into a repository", cwd: "{out}", command: "git -C {repo} clone " + url + " c",
			why: inRepo("{repo}/c"),
		},
		{name: "-C under the home", cwd: "{repo}", command: "git -C ~/src clone " + url + " c"},
		{
			name: "-C with a quoted tilde", cwd: "{out}", command: "git -C '~/src' clone " + url + " c",
			why: unread("c"), part: "git -C ~/src clone " + url + " c",
		},
		{
			name: "one code-running option of git's own", cwd: "{out}",
			command: "git --config-env=a=B clone " + url + " c", why: option("--config-env=a=B"),
		},
		{
			name: "an option of git's own after -C", cwd: "{out}",
			command: "git -C {out} --git-dir=/x clone " + url + " c", why: option("--git-dir=/x"),
		},
		{
			name: "unread -C", cwd: "{out}", command: "git -C $D clone " + url + " c",
			why: unread("c"),
		},
		{
			name: "inside a repository", cwd: "{out}", command: "git clone " + url + " {repo}/sub/c",
			why: inRepo("{repo}/sub/c"),
		},
		{
			name: "inside a bare repository", cwd: "{out}", command: "git clone " + url + " {bare}/c",
			why: "its destination {bare}/c lies inside the git repository {bare}",
		},
		{
			name: "through a symlink", cwd: "{out}", command: "git clone " + url + " link/c",
			why: inRepo("{repo}/sub/c"),
		},
		{
			name: "symlink then parent", cwd: "{out}", command: "git clone " + url + " {link}/../c",
			why: inRepo("{repo}/c"),
		},
		{
			name: "dangling symlink", cwd: "{out}", command: "git clone " + url + " {dangling}",
			why: unread("{dangling}"),
		},
		{name: "unassigned variable", cwd: "{out}", command: "git clone " + url + " $S/c", why: unread("$S/c")},
		{
			name: "variable from a command", cwd: "{out}", command: "S=$(mktemp -d); git clone " + url + " $S/c",
			why: unread("$S/c"), part: "git clone " + url + " $S/c",
		},
		{name: "glob", cwd: "{out}", command: "git clone " + url + " /tmp/*", why: unread("/tmp/*")},
		{
			name: "empty destination", cwd: "{out}", command: "git clone " + url + " ''",
			why: unread(""), part: "git clone " + url,
		},
		{
			name: "unread source without destination", cwd: "{out}", command: "git clone $U",
			why: "its source `$U` cannot be read from the command",
		},
		{
			name: "unread path in a source", cwd: "{out}", command: "git clone https://h/$R {out}/c",
		},
		{name: "no repository", cwd: "{out}", command: "git clone -q", why: "it names no repository"},
		{
			name: "too many operands", cwd: "{out}", command: "git clone " + url + " a b",
			why: "it names more than a repository and a destination",
		},
		{
			name: "under xargs", cwd: "{out}", command: "cat list | xargs git clone " + url,
			why: "`xargs` or `find -execdir` changes what it clones or where", part: "git clone " + url,
		},
		{name: "-c", cwd: "{out}", command: "git clone -c core.hooksPath=h " + url + " c", why: option("-c")},
		{name: "-c in a cluster", cwd: "{out}", command: "git clone -qcx.y=z " + url + " c", why: option("-qcx.y=z")},
		{name: "--config", cwd: "{out}", command: "git clone --config=a.b=c " + url, why: option("--config=a.b=c")},
		{name: "--template", cwd: "{out}", command: "git clone --template=/t " + url, why: option("--template=/t")},
		{name: "abbreviated", cwd: "{out}", command: "git clone --templ=/t " + url, why: option("--templ=/t")},
		{
			name: "--separate-git-dir", cwd: "{out}", command: "git clone --separate-git-dir /r " + url,
			why: option("--separate-git-dir"),
		},
		{name: "-u", cwd: "{out}", command: "git clone -u /bin/x " + url, why: option("-u")},
		{
			name: "--upload-pack after the source", cwd: "{out}", command: "git clone " + url + " --upload-pack=x",
			why: option("--upload-pack=x"),
		},
		{name: "git -c", cwd: "{out}", command: "git -c a.b=c clone " + url, why: option("-c")},
		{
			name: "git --config-env", cwd: "{out}", command: "git --config-env=a=B clone " + url,
			why: option("--config-env=a=B"),
		},
		{
			name: "git environment", cwd: "{out}", command: "GIT_TEMPLATE_DIR=/t git clone " + url,
			why:  "`GIT_TEMPLATE_DIR`, set for it, can run code or write outside the new folder",
			part: "git clone " + url,
		},
		{name: "harmless git environment", cwd: "{out}", command: "GIT_TERMINAL_PROMPT=0 git clone " + url},
		{
			name: "ext transport", cwd: "{out}", command: "git clone 'ext::sh -c id' c",
			why: "its source `ext::sh -c id` runs a command instead of fetching", part: "git clone ext::sh -c id c",
		},
		{
			name: "unknown transport", cwd: "{out}", command: "git clone foo://h/y c",
			why: "its source `foo://h/y` runs a command instead of fetching",
		},
		{
			name: "commit in the new clone", cwd: "{out}",
			command: "git clone " + url + " {out}/c && git -C {out}/c commit -m x",
			why:     "commit", part: "git -C {out}/c commit -m x",
		},
		{name: "ls-remote", cwd: "{repo}", command: "git ls-remote " + url},
	} {
		t.Run(test.name, func(t *testing.T) {
			command, cwd := fill(test.command), fill(test.cwd)
			part := fill(test.part)
			if part == "" {
				part = command
			}
			blocked := "git-guard blocked `" + part + "`: " + fill(test.why) + "." + wayOut
			// A write inside the clone keeps the verdict every other git write has.
			claude, engine := blocked, blocked
			if test.why == "commit" {
				claude = "git-guard blocked `" + part + "`.\n" + gitGuardRemedy
				engine = "git-guard blocked `" + part + "`.\n" + engineGuardGitBan
			}
			if test.why == "" {
				claude, engine = "", ""
			}
			for _, agent := range []string{"", gitGuardExecutor} {
				code, stdout, stderr := runGitGuard(t, gitGuardPayload(t, "Bash", command, cwd, agent))
				got := ""
				if stdout != "" {
					got = gitGuardDenyReason(t, stdout)
				}
				if code != 0 || got != claude {
					t.Fatalf("claude %q: code=%d stderr=%q reason=\n%s\nwant\n%s", agent, code, stderr, got, claude)
				}
			}
			for _, id := range []string{"codex", "opencode"} {
				requireEngineGuard(t, id, engineGuardShellCall(id, command, cwd), engine)
			}
		})
	}
}
