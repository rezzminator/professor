package hookentry

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestEngineGuardCodexMainChatRunsTheCommittedWorktreeScript holds the worktree script to a Codex
// main chat, told by its rollout's session_meta, while git tracks the script unchanged; every
// sub-agent, unread or unknown thread, OpenCode and every other git write stay denied.
func TestEngineGuardCodexMainChatRunsTheCommittedWorktreeScript(t *testing.T) {
	engineGuardFixture(t)
	committed, edited := gitGuardScriptRepo(t, true, false, false), gitGuardScriptRepo(t, true, true, false)
	script := filepath.Join(committed, gitGuardWorktreeSh)
	editedScript := filepath.Join(edited, gitGuardWorktreeSh)
	// copied is the committed script's bytes at the same relative path outside any repo.
	copied := filepath.Join(t.TempDir(), gitGuardWorktreeSh)
	body, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(copied), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := testjail.WriteExecutableNeverRun(copied, body, 0o755); err != nil {
		t.Fatal(err)
	}
	rollouts := t.TempDir()
	rollout := func(name, body string) string {
		t.Helper()
		path := filepath.Join(rollouts, name+".jsonl")
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	meta := func(payload string) string { return `{"type":"session_meta","payload":` + payload + "}\n" }
	main := rollout("main", meta(`{"id":"main","session_id":"main","source":"cli","thread_source":"user"}`))
	fork := rollout("fork", meta(`{"id":"fork","session_id":"fork","forked_from_id":"main",`+
		`"source":"cli","thread_source":"user"}`))
	sub := rollout("sub", meta(`{"id":"sub","session_id":"sub","source":{"subagent":{"thread_spawn":`+
		`{"parent_thread_id":"main","agent_path":"/root/fix"}}}}`))
	unknown := rollout("unknown", meta(`{"id":"odd","session_id":"odd"}`))
	malformed := rollout("malformed", "{not json\n")
	noMeta := rollout("nometa", `{"type":"response_item","payload":{}}`+"\n")
	missing := filepath.Join(rollouts, "gone.jsonl")
	// builder makes a repo whose committed worktree script runs its committed build.py, by default one
	// whose writes the guard cannot read (a subprocess) and whose text names CLAUDE.md in a comparison;
	// edited leaves build.py changed from HEAD.
	builder := func(build string, edited bool) string {
		repo := t.TempDir()
		files := map[string]string{
			gitGuardWorktreeSh: "#!/bin/bash\nROOT=\"$(cd \"$(dirname \"$0\")/../..\" && pwd)\"\n" +
				"land_build() {\n  if ( cd \"$ROOT\" && nice -n 10 python3 build.py >/dev/null ); then echo built; fi\n}\n" +
				"case \"$1\" in land) land_build ;; *) echo \"$1\" ;; esac\n",
			"build.py": cmp.Or(build, "import os, shutil, subprocess\n\n"+
				"def copy_tree(src, dst, keep):\n    for name in os.listdir(src):\n        if keep(name):\n"+
				"            shutil.copy(os.path.join(src, name), dst)\n\n"+
				"subprocess.run([\"node\", \"strip.js\"], check=True)\n"+
				"copy_tree(\"src\", \"dist\", lambda name: name != \"CLAUDE.md\")\n"),
		}
		for name, body := range files {
			path := filepath.Join(repo, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := testjail.WriteExecutableNeverRun(path, []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		gitGuardScriptGit(t, repo, "init", "-q")
		gitGuardScriptGit(t, repo, "add", ".")
		gitGuardScriptGit(t, repo, "commit", "-q", "-m", "probe")
		if edited {
			body := "import os\nopen(os.environ['T'], 'w').write('x')  # CLAUDE.md\n"
			if err := os.WriteFile(filepath.Join(repo, "build.py"), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return repo
	}
	building, buildEdited := builder("", false), builder("", true)
	buildWriting := builder("open('CLAUDE.md', 'w').write('x')\n", false)
	buildEscapingWrite := builder(
		"import subprocess\nsubprocess.run(['true'])\nopen('CLAUDE.md', 'w').write('x')\n",
		false,
	)
	fileDenied := func(paths ...string) string {
		return "engine-guard blocked a write to " + strings.Join(paths, ", ") + ". " + engineGuardFileBan
	}
	denied := func(command string, hint bool) string {
		want := "git-guard blocked `" + command + "`.\n" + engineGuardGitBan
		if hint {
			want += "\n" + engineGuardCodexScriptHint
		}
		return want
	}
	global := gitGuardGlobalWorld(t)
	unchecked := gitGuardGlobalWorld(t)
	unchecked.write(t, filepath.Join(unchecked.project, "tools", "check.sh"), "#!/bin/sh\ngit push\n")
	t.Setenv("HOME", global.home)
	for _, row := range []struct {
		name, engine, command, cwd, session, transcript, agentType, want string
	}{
		{name: "main chat create", command: "bash " + script + " create x", session: "main", transcript: main},
		{name: "main chat land", command: script + " land x -m wip", session: "main", transcript: main},
		{name: "main chat remove", command: script + " remove x --delete-branch", session: "main", transcript: main},
		{name: "main chat list", command: script + " list", session: "main", transcript: main},
		{name: "main chat prune", command: script + " prune", session: "main", transcript: main},
		{name: "main chat sync", command: script + " sync x", session: "main", transcript: main},
		{
			name: "main chat relative script", command: "bash .claude/scripts/worktree.sh land x", cwd: committed,
			session: "main", transcript: main,
		},
		{name: "forked main chat land", command: script + " land x", session: "fork", transcript: fork},
		{
			name: "main chat script running a committed build", command: building + "/" + gitGuardWorktreeSh + " list",
			cwd: building, session: "main", transcript: main,
		},
		{
			name: "main chat relative script running a committed build", command: gitGuardWorktreeSh + " sync demo",
			cwd: building, session: "main", transcript: main,
		},
		{
			name: "main chat script running a committed build chained to a write", cwd: building,
			command: gitGuardWorktreeSh + " list && echo x > CLAUDE.md", session: "main", transcript: main,
			want: fileDenied(filepath.Join(building, "CLAUDE.md")),
		},
		{
			name: "main chat script running an edited build", command: gitGuardWorktreeSh + " list", cwd: buildEdited,
			session: "main", transcript: main, want: fileDenied(filepath.Join(buildEdited, "CLAUDE.md")),
		},
		{
			name: "main chat script running a committed build writing CLAUDE.md", command: gitGuardWorktreeSh + " list",
			cwd: buildWriting, session: "main", transcript: main, want: fileDenied(filepath.Join(buildWriting, "CLAUDE.md")),
		},
		{
			name: "main chat script running a committed build with a subprocess writing CLAUDE.md", cwd: buildEscapingWrite,
			command: gitGuardWorktreeSh + " list", session: "main", transcript: main,
			want: fileDenied(filepath.Join(buildEscapingWrite, "CLAUDE.md")),
		},
		{
			name: "main chat global script", command: global.installed() + " land x", cwd: global.project,
			session: "main", transcript: main,
		},
		{
			name: "main chat global script beside an edited check", command: global.installed() + " land x",
			cwd: unchecked.project, session: "main", transcript: main,
			want: strings.Replace(denied(global.installed()+" land x", true), "\nthe worktree script", "\ngit-guard: "+
				filepath.Join(unchecked.project, "tools", "check.sh")+", which "+
				filepath.Join(unchecked.project, gitGuardSettings)+" names, is not committed unchanged.\nthe worktree script", 1),
		},
		{
			name: "sub-agent global script", command: global.installed() + " land x", cwd: global.project,
			session: "sub", transcript: sub, agentType: "worker", want: denied(global.installed()+" land x", true),
		},
		{
			name: "sub-agent land", command: script + " land x", session: "sub", transcript: sub, agentType: "worker",
			want: denied(script+" land x", true),
		},
		{
			name: "unknown thread source", command: script + " land x", session: "odd", transcript: unknown,
			want: denied(script+" land x", true),
		},
		{
			name: "malformed rollout", command: script + " land x", session: "main", transcript: malformed,
			want: denied(script+" land x", true),
		},
		{
			name: "rollout without session_meta", command: script + " land x", session: "main", transcript: noMeta,
			want: denied(script+" land x", true),
		},
		{
			name: "missing rollout", command: script + " land x", session: "main", transcript: missing,
			want: denied(script+" land x", true),
		},
		{
			name: "no transcript_path", command: script + " land x", session: "main",
			want: denied(script+" land x", true),
		},
		{
			name: "relative transcript_path", command: script + " land x", session: "main", transcript: "main.jsonl",
			want: denied(script+" land x", true),
		},
		{
			name: "session_id of another thread", command: script + " land x", session: "sub", transcript: main,
			want: denied(script+" land x", true),
		},
		{
			name: "no session_id", command: script + " land x", transcript: main,
			want: denied(script+" land x", true),
		},
		{
			name: "main chat edited script", command: editedScript + " land x", session: "main", transcript: main,
			want: denied(editedScript+" land x", true),
		},
		{
			name: "main chat land chained to a push", command: script + " land x && git push", session: "main",
			transcript: main, want: denied("git push", false),
		},
		{
			name: "main chat script copied out of the repo", command: "bash " + copied + " land x", session: "main",
			transcript: main, want: denied("bash "+copied+" land x", true),
		},
		{
			name: "main chat git commit", command: "git commit -m x", session: "main", transcript: main,
			want: denied("git commit -m x", false),
		},
		{
			name: "main chat git worktree add", command: "git worktree add ../w", session: "main", transcript: main,
			want: denied("git worktree add ../w", false),
		},
		{
			name: "opencode main payload", engine: "opencode", command: script + " land x", session: "main",
			transcript: main, want: denied(script+" land x", false),
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			engine := row.engine
			if engine == "" {
				engine = "codex"
			}
			cwd := row.cwd
			if cwd == "" {
				cwd = committed
			}
			payload := engineGuardShellCall(engine, row.command, cwd)
			delete(payload, "agent_type")
			for key, value := range map[string]string{
				"session_id": row.session, "transcript_path": row.transcript, "agent_type": row.agentType,
			} {
				if value != "" {
					payload[key] = value
				}
			}
			requireEngineGuard(t, engine, payload, row.want)
		})
	}
}
