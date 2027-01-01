package hookentry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// engineGuardWorld is one HOME and a project in it with its own worktree script.
type engineGuardWorld struct{ home, project string }

// engineGuardFixture makes an engineGuardWorld, with no engine config dir
// named in the environment.
func engineGuardFixture(t *testing.T) engineGuardWorld {
	t.Helper()
	f := engineGuardWorld{home: t.TempDir()}
	f.project = filepath.Join(f.home, "proj")
	t.Setenv("HOME", f.home)
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "OPENCODE_CONFIG_DIR", "XDG_CONFIG_HOME"} {
		t.Setenv(name, "")
	}
	script := filepath.Join(f.project, gitGuardWorktreeSh)
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("echo list\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func runEngineGuard(t *testing.T, engine string, payload map[string]any) (int, string, string) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	var stdout, stderr bytes.Buffer
	code := EngineGuardWith([]string{"--engine", engine}, bytes.NewReader(raw), &stdout, &stderr, guardGitModel)
	return code, stdout.String(), stderr.String()
}

// engineGuardShellCall is a shell call as each engine sends it: Codex's Bash
// with a sub-agent's agent_type (gitter is no exemption here),
// OpenCode's bash with the plugin's three keys.
func engineGuardShellCall(engine, command, cwd string) map[string]any {
	if engine == "codex" {
		return map[string]any{
			"tool_name": "Bash", "tool_input": map[string]any{"command": command}, "cwd": cwd, "agent_type": "gitter",
		}
	}
	return map[string]any{"tool_name": "bash", "tool_input": map[string]any{"command": command}, "cwd": cwd}
}

func requireEngineGuard(t *testing.T, engine string, payload map[string]any, want string) {
	t.Helper()
	code, stdout, stderr := runEngineGuard(t, engine, payload)
	if want == "" {
		if code != 0 || stdout != "" || stderr != "" {
			t.Fatalf(
				"%s: code=%d stdout=%q stderr=%q, want allowed in silence\npayload=%v",
				engine,
				code,
				stdout,
				stderr,
				payload,
			)
		}
		return
	}
	if code != 0 || !strings.Contains(stdout, gitGuardDenied) {
		t.Fatalf("%s: code=%d stdout=%q stderr=%q, want a deny\npayload=%v", engine, code, stdout, stderr, payload)
	}
	if reason := gitGuardDenyReason(t, stdout); reason != want {
		t.Fatalf("%s: reason=\n%s\nwant\n%s\npayload=%v", engine, reason, want, payload)
	}
}

func TestEngineGuardGit(t *testing.T) {
	f := engineGuardFixture(t)
	denied := []string{
		"git commit -m x", "git push origin develop", "git tag v1", "git tag -d v1", "git merge topic",
		"git rebase main", "git reset --hard", "git cherry-pick abc", "git revert abc", "git am p.mbox",
		"git stash", "git stash push -- notes.md", "git stash pop", "git stash drop", "git checkout -b topic",
		"git checkout main", "git switch topic", "git branch topic", "git branch -D topic",
		"git worktree add ../w", "git worktree remove w", "git fetch", "git pull", "git clean -fd",
		"git rm notes.md", "git mv notes.md n.md", "git add notes.md", "git apply --index ok.diff",
		"git notes add -m x", "git update-ref refs/heads/x HEAD", "git config user.name x",
		"git submodule update", "git gc", "git prune", "git -C ../proj commit -m x",
		"git bisect start", "git sparse-checkout set src", "git init sub", "git reflog expire --all",
		"git read-tree HEAD", "git commit-tree HEAD^{tree}", "git maintenance run", "git co main",
		"bash .claude/scripts/worktree.sh list",
		"git submodule init", "git submodule foreach git commit -m x", "git config edit", "git worktree",
		"git remote rename a b",
	}
	allowed := []string{
		"git status", "git log --oneline", "git diff", "git show HEAD", "git blame notes.md", "git branch",
		"git branch --list", "git tag", "git tag -l", "git ls-files", "git ls-remote origin develop",
		"git rev-parse HEAD", "git config --get user.name", "git grep x", "git stash list", "git stash show",
		"git apply --check ok.diff", "git apply ok.diff", "git checkout -- notes.md",
		"git --version", "git rev-list HEAD", "git cat-file -p HEAD", "git reflog", "git merge-base a b",
		"git submodule status", "git submodule foreach git status", "git config get user.name", "git remote -v",
		"git worktree list", "for r in a b; do git -C $r status; done",
	}
	for _, engine := range []string{"codex", "opencode"} {
		for _, command := range denied {
			want := "git-guard blocked `" + command + "`.\n" + engineGuardGitBan
			if engine == "codex" && strings.Contains(command, gitGuardWorktreeSh) {
				want += "\n" + engineGuardCodexScriptHint
			}
			requireEngineGuard(t, engine, engineGuardShellCall(engine, command, f.project), want)
		}
		for _, command := range allowed {
			requireEngineGuard(t, engine, engineGuardShellCall(engine, command, f.project), "")
		}
	}
}

// TestEngineGuardJudgesOnlyTheShellsGit: a call of any other tool and a shell
// command that writes files pass in silence, and OpenCode's workdir is the
// directory git is judged in.
func TestEngineGuardJudgesOnlyTheShellsGit(t *testing.T) {
	f := engineGuardFixture(t)
	repo, out := filepath.Join(f.home, "repo"), filepath.Join(f.home, "out")
	for _, dir := range []string{filepath.Join(repo, ".git"), out} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const patch = "*** Begin Patch\n*** Add File: AGENTS.md\n+git commit -m x\n*** End Patch\n"
	for _, row := range []struct {
		engine, tool string
		input        map[string]any
	}{
		{"codex", "apply_patch", map[string]any{"command": patch}},
		{"codex", "apply_patch", map[string]any{"command": "git commit -m x"}},
		{"opencode", "apply_patch", map[string]any{"patchText": patch}},
		{"opencode", "write", map[string]any{"filePath": "CLAUDE.md", "content": "git commit -m x"}},
		{"opencode", "edit", map[string]any{"filePath": ".codex/config.toml"}},
	} {
		payload := map[string]any{"tool_name": row.tool, "tool_input": row.input, "cwd": f.project}
		requireEngineGuard(t, row.engine, payload, "")
	}
	for _, engine := range []string{"codex", "opencode"} {
		for _, command := range []string{
			"echo x > AGENTS.md", "sed -i s/a/b/ .claude/rules/x.md", "cp notes.md ~/.codex/hooks.json", "python3 new.py",
		} {
			requireEngineGuard(t, engine, engineGuardShellCall(engine, command, f.project), "")
		}
	}
	const clone = "git clone https://github.com/x/y.git"
	shell := func(cwd, workdir string) map[string]any {
		return map[string]any{
			"tool_name": "bash", "tool_input": map[string]any{"command": clone, "workdir": workdir}, "cwd": cwd,
		}
	}
	requireEngineGuard(t, "opencode", shell(repo, "../out"), "")
	if code, stdout, stderr := runEngineGuard(t, "opencode", shell(out, repo)); code != 0 ||
		!strings.Contains(stdout, "lies inside the git repository "+repo) {
		t.Fatalf("clone in workdir %s: code=%d stdout=%q stderr=%q, want a deny", repo, code, stdout, stderr)
	}
}

func TestEngineGuardEngineFlag(t *testing.T) {
	for _, row := range []struct {
		args []string
		want string
	}{{nil, "2 \"\" pfm internal engine-guard: want --engine codex|opencode, got []\nusage: pfm internal engine-guard --engine codex|opencode\n"}, {[]string{"--engine"}, "2 \"\" pfm internal engine-guard: want --engine codex|opencode, got [\"--engine\"]\nusage: pfm internal engine-guard --engine codex|opencode\n"}, {[]string{"--engine", "claude"}, "2 \"\" pfm internal engine-guard: engine \"claude\" has no engine guard (codex or opencode)\nusage: pfm internal engine-guard --engine codex|opencode\n"}, {[]string{"--engine", "bogus"}, "2 \"\" pfm internal engine-guard: unknown engine \"bogus\" (want cc/claude, cx/codex, om/omp, ox/opencode)\nusage: pfm internal engine-guard --engine codex|opencode\n"}} {
		var stdout, stderr bytes.Buffer
		code := EngineGuard(row.args, strings.NewReader(`{}`), &stdout, &stderr)
		if got := fmt.Sprintf("%d %q %s", code, stdout.String(), stderr.String()); got != row.want {
			t.Errorf("args=%q: code stdout stderr = %q, want %q", row.args, got, row.want)
		}
	}
}
