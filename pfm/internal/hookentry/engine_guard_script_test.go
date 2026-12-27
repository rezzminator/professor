package hookentry

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// A script the engine could not have changed runs whatever the guard cannot
// read in it: a framework file (a plugin copy pfm install made among them), or a file git tracks
// unchanged from HEAD.
// What such a script plainly writes, and any changed or untracked script it
// runs, is still judged in full.
func TestEngineGuardTrustsUnchangedScripts(t *testing.T) {
	f := engineGuardFixture(t)
	repo := filepath.Join(f.project, "repo")
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		argv := append([]string{
			"git", "-C", repo, "-c", "user.name=probe", "-c", "user.email=probe@example.invalid",
			"-c", "commit.gpgsign=false",
		}, args...)
		result, err := guardGitModel.Run(context.Background(), argv, deps.RunOptions{})
		if err != nil || result.ExitCode != 0 {
			t.Fatalf("git %v: exit %d: %v: %s", args, result.ExitCode, err, result.Stderr)
		}
	}
	write("gate.sh", "node --test $@\n")
	write("changed.sh", "node --test $@\n")
	write("calls-changed.sh", "bash changed.sh \"$1\"\n")
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "probe")
	write("changed.sh", "node --test $@ # edited\n")
	write("untracked.sh", "node --test $@\n")
	write(".claude/scripts/test.sh", "node --test $@\nf() { cp AGENTS.md \"$1\"; }\nf \"$1\"\n")
	write(".claude/scripts/writes.sh", "echo y > AGENTS.md\n")
	write(".claude/scripts/runs-ack.sh", "bash untracked-ack.sh \"$1\"\n")
	write("untracked-ack.sh", "f() { cp AGENTS.md \"$1\"; }\nf \"$1\"\n")
	// A plugin program pfm install copied: its ".git" strings are a skip-list and a name compare, and its
	// one write is computed; the same bytes planted where the engine may write are read in full.
	kit := "SKIP_DIRS = {\".git\", \"node_modules\"}\nimport os, sys\n" +
		"print([n for n in os.listdir('.') if n != \".git\"])\n" +
		"open(os.path.join(sys.argv[1], 'run', 'q.md'), 'w').write('x')\n"
	plugin := filepath.Join(f.home, ".local", "share", "professor-dev", "plugins", "flights", "skills", "kit")
	planted := filepath.Join(f.project, "planted")
	for path, body := range map[string]string{
		filepath.Join(plugin, "kit.py"): kit, filepath.Join(planted, "kit.py"): kit,
		filepath.Join(plugin, "pack", "__main__.py"): kit, filepath.Join(planted, "pack", "__main__.py"): kit,
		filepath.Join(planted, "bare", "other.py"): kit,
		filepath.Join(plugin, "writes.py"):         "open('CLAUDE.md', 'w').write('x')\nopen('.git/HEAD', 'w').write('x')\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	blindDeny := func(command string) string {
		return "engine-guard blocked `" + command + "`: " + engineGuardBlindLine
	}
	fileDeny := func(paths ...string) string {
		return "engine-guard blocked a write to " + strings.Join(paths, ", ") + ". " + engineGuardFileBan
	}
	out := filepath.Join(t.TempDir(), "r")
	for _, row := range []struct{ command, want string }{
		{"python3 " + filepath.Join(plugin, "kit.py") + " " + out, ""},
		{"python3 " + filepath.Join(planted, "kit.py") + " " + out, fileDeny(filepath.Join(repo, ".git"))},
		// A folder python runs is its __main__.py; one without is no program.
		{"python3 -I -B " + filepath.Join(plugin, "pack") + " " + out, ""},
		{"python3 -I -B " + filepath.Join(planted, "pack") + " " + out, fileDeny(filepath.Join(repo, ".git"))},
		{
			"python3 " + filepath.Join(planted, "bare") + " " + out,
			blindDeny("python3 " + filepath.Join(planted, "bare") + " " + out),
		},
		{"bash " + filepath.Join(planted, "pack"), blindDeny("bash " + filepath.Join(planted, "pack"))},
		{
			"python3 " + filepath.Join(plugin, "writes.py"),
			fileDeny(filepath.Join(repo, "CLAUDE.md"), filepath.Join(repo, ".git", "HEAD")),
		},
		{"cp gate.sh " + filepath.Join(plugin, "kit.py"), fileDeny(filepath.Join(plugin, "kit.py"))},
		{"bash gate.sh x", ""},
		{"bash changed.sh x", blindDeny("node --test $@")},
		// A committed script this call rewrites first is no longer the committed one.
		{"cp untracked.sh gate.sh && bash gate.sh x", blindDeny("node --test $@")},
		{"cat > gate.sh <<'X'\nnode --test $@\nX\nbash gate.sh x", blindDeny("node --test $@")},
		{"bash untracked.sh x", blindDeny("node --test $@")},
		{"bash calls-changed.sh x", blindDeny("node --test $@")},
		{"./.claude/scripts/test.sh x", ""},
		{"bash .claude/scripts/writes.sh", fileDeny(filepath.Join(repo, "AGENTS.md"))},
		{"bash .claude/scripts/runs-ack.sh x", engineGuardUnreadable},
	} {
		t.Run(row.command, func(t *testing.T) {
			requireEngineGuard(t, "codex", engineGuardShellCall("codex", row.command, repo), row.want)
		})
	}
}
