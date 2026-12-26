package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestChatSaveDispatchUsesScopedCallerRepository(t *testing.T) {
	root := t.TempDir()
	transcriptPath := filepath.Join(root, "caller.jsonl")
	if err := os.WriteFile(
		transcriptPath,
		[]byte(`{"type":"user","message":{"content":"scoped save"}}`+"\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "saved.md")
	callerCWD := filepath.Join(root, "caller-repository")
	if err := os.MkdirAll(callerCWD, 0o700); err != nil {
		t.Fatal(err)
	}
	git := &deps.FakeRunner{}
	git.ScriptLookPath("git", "scripted-git", nil)
	git.Script(
		[]string{"scripted-git", "rev-parse", "--is-inside-work-tree"},
		deps.RunResult{Stdout: []byte("true\n")},
		nil,
	)
	git.Script(
		[]string{"scripted-git", branchAction, "--show-current"},
		deps.RunResult{Stdout: []byte("caller-snapshot\n")},
		nil,
	)
	git.Script([]string{"scripted-git", "status", "--short"}, deps.RunResult{}, nil)
	git.Script([]string{"scripted-git", "worktree", "list"}, deps.RunResult{}, nil)
	previousRunner := commandRunner
	commandRunner = git
	t.Cleanup(func() { commandRunner = previousRunner })
	asked := serveCrosschat(t, func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		if call.Tool == "read" {
			return chatrouter.FakeAnswer{Text: `[{"role":"user","text":"one"},{"role":"assistant","text":"two"}]`}
		}
		// crosschat appends the transcript; the fake stands for that write.
		if err := os.WriteFile(target, []byte("# Transcript\n"), 0o600); err != nil {
			t.Error(err)
		}
		return chatrouter.FakeAnswer{JSON: map[string]any{"file": target}}
	})
	ctx := pfmchat.WithResolvedSelf(context.Background(), headless.Chat{CWD: callerCWD})
	var stdout, stderr bytes.Buffer
	if code := runChatWithRuntime(
		[]string{"save", target, transcriptPath},
		strings.NewReader(""),
		&stdout,
		&stderr,
		commandRuntime{},
		ctx,
	); code != 0 {
		t.Fatalf("save code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	saved, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	want := "# Transcript\n\n---\n\n# ENVIRONMENT SNAPSHOT (script-dumped)\n\n" +
		"Branch: caller-snapshot\n\n```\n```\n\nWorktrees:\n```\n```\n"
	wantLine := fmt.Sprintf("Appended transcript (1 user records) + env snapshot -> %s (%d bytes total)\n",
		target, len(want))
	if string(saved) != want || stdout.String() != wantLine {
		t.Fatalf("saved %q, printed %q; want %q and %q", saved, stdout.String(), want, wantLine)
	}
	if got, want := asked(), []string{
		`read {"args":["` + transcriptPath + `"],"json":true,"tail":"1073741824"}`,
		`save {"args":["` + target + `"],"transcript":"` + transcriptPath + `"}`,
	}; !slices.Equal(got, want) {
		t.Fatalf("asked %q, want %q", got, want)
	}
	for index, call := range git.Calls() {
		if call.Opts.Dir != callerCWD {
			t.Errorf("git call %d ran in %q, want the caller repository %q", index, call.Opts.Dir, callerCWD)
		}
	}
	if len(git.Calls()) != 4 {
		t.Errorf("git calls = %d, want the four snapshot probes", len(git.Calls()))
	}
}

// excerptChat is a jailed Claude registry holding one transcript, an excerpt file of it, and a crosschat
// that finds the excerpt there, beside a runner-up, the asking session and hits outside pfm's registry.
func excerptChat(t *testing.T) (registry, excerpt, path string, asked func() []string) {
	t.Helper()
	root := t.TempDir()
	registry = filepath.Join(root, "projects")
	path = filepath.Join(registry, "project", "30303030-3030-4030-8030-303030303030.jsonl")
	other := filepath.Join(registry, "project", "40404040-4040-4040-8040-404040404040.jsonl")
	for _, file := range []string{path, other} {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	excerpt = filepath.Join(root, "excerpt.txt")
	if err := os.WriteFile(
		excerpt,
		[]byte("a long distinctive sentence carried across the registry\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PFM_HOME", filepath.Join(root, "home"))
	t.Setenv("PFM_CLAUDE_ROOTS", registry)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "asker")
	hit := func(engine, path string, hits int) map[string]any {
		return map[string]any{
			"engine": engine, "path": path, "hits": hits, "needles": 2,
			"first": "2026-01-02T03:04:05Z", "last": "2026-01-02T03:04:06.5Z",
		}
	}
	asked = serveCrosschat(t, func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		if call.Tool == "read" {
			return chatrouter.FakeAnswer{
				Text: `[{"role":"user","text":"hi"},{"role":"tool","tool":"Bash","text":"ls"},{"role":"assistant","text":"ok"}]`,
			}
		}
		return chatrouter.FakeAnswer{JSON: map[string]any{"hits": []any{
			hit("claude", other, 1), hit("codex", other, 2), hit("claude", filepath.Join(root, "elsewhere.jsonl"), 2),
			hit("claude", filepath.Join(registry, "project", "asker.jsonl"), 2), hit("claude", path, 2),
		}, "unread": []any{}}}
	})
	return registry, excerpt, path, asked
}

func TestChatFindAsksCrosschatAboutPfmsClaudeRegistry(t *testing.T) {
	registry, excerpt, path, asked := excerptChat(t)
	var stdout, stderr bytes.Buffer
	code := run([]string{"chat", "find", excerpt}, &stdout, &stderr)
	other := filepath.Join(registry, "project", "40404040-4040-4040-8040-404040404040.jsonl")
	wantErr := "Matched session: 30303030-3030-4030-8030-303030303030 (2/2 needles hit)\n" +
		"Range: 2026-01-02T03:04:05Z -> 2026-01-02T03:04:06.5Z\nOther candidates (hits, file):\n  1 " + other + "\n"
	wantOut := "30303030-3030-4030-8030-303030303030\t" + path + "\n"
	wantAsked := []string{
		`find {"also-home":["` + filepath.Dir(registry) + `"],"args":["` + excerpt + `"],"json":true}`,
	}
	if code != 0 || stdout.String() != wantOut || stderr.String() != wantErr || !slices.Equal(asked(), wantAsked) {
		t.Fatalf("chat find = %d\nstdout %q\nstderr %q\nasked %q\nwant %q\n%q\n%q",
			code, stdout.String(), stderr.String(), asked(), wantOut, wantErr, wantAsked)
	}
}

// TestChatReadExcerptWritesUnderSIDDirNotCWDTmp: the extracted chat lands under SIDDir, never in a
// cwd-relative tmp/, holding what crosschat read of the matched transcript.
func TestChatReadExcerptWritesUnderSIDDirNotCWDTmp(t *testing.T) {
	_, excerpt, path, _ := excerptChat(t)
	sidDir := filepath.Join(t.TempDir(), "sid")
	t.Setenv("PFM_SID_DIR", sidDir)
	cwd := t.TempDir()
	t.Chdir(cwd)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"chat", "read", excerpt}, &stdout, &stderr); code != 0 {
		t.Fatalf("chat read code=%d stderr=%q", code, stderr.String())
	}
	const id = "30303030-3030-4030-8030-303030303030"
	wantOut := filepath.Join(sidDir, "chat-loads", id+".md")
	want := "# Loaded chat — session " + id + "\n\nSource: " + path + "\n" +
		"Range: 2026-01-02T03:04:05Z -> 2026-01-02T03:04:06.5Z\n" +
		"Visible chat text only — thinking and tool outputs are not recorded here.\n\n" +
		"## USER\n\nhi\n\n> [tools: Bash]\n\n## ASSISTANT\n\nok\n\n"
	content, err := os.ReadFile(wantOut)
	if err != nil || string(content) != want {
		t.Fatalf("%s = %q, %v; want %q", wantOut, content, err, want)
	}
	if got := "Extracted -> " + wantOut + " (" + strconv.Itoa(
		strings.Count(want, "\n"),
	) + " lines)\n"; stdout.String() != got {
		t.Fatalf("stdout=%q, want %q", stdout.String(), got)
	}
	if _, err := os.Stat(filepath.Join(cwd, "tmp")); !os.IsNotExist(err) {
		t.Fatalf("chat read left a cwd-relative tmp/: err=%v", err)
	}
}

// TestChatReadExcerptResolveFailureNeverFallsBackToCWD pins the named-error
// path: an empty runtime.Paths.SIDDir sends chat read to paths.Resolve() —
// when that resolution itself fails (here, the test-jail refusal to touch a
// real operator HOME), chat read names the failure and writes nothing,
// rather than silently falling back to a cwd-relative tmp/.
func TestChatReadExcerptResolveFailureNeverFallsBackToCWD(t *testing.T) {
	registry, excerpt, _, _ := excerptChat(t)
	// The package jail already pins PFM_HOME for the whole test binary
	// (internal/testjail.jailHome); override it back to empty here so
	// paths.Resolve() (reached because the runtime below carries no SIDDir)
	// hits the test-jail refusal to touch a real operator HOME
	// (internal/paths.HomeFrom) and returns an error.
	t.Setenv("PFM_HOME", "")
	runtime := commandRuntime{
		Paths: paths.Values{
			Home:  t.TempDir(),
			Roots: map[pfmengine.ID][]string{pfmengine.Claude: {registry}},
		},
	}

	cwd := t.TempDir()
	t.Chdir(cwd)

	var stdout, stderr bytes.Buffer
	code := runChatReadExcerpt([]string{excerpt}, &stdout, &stderr, runtime)
	_, resolveErr := paths.Resolve()
	if want := fmt.Sprintf(
		"pfm chat read: resolve output directory: %v\n",
		resolveErr,
	); code != 1 ||
		stderr.String() != want {
		t.Fatalf("code=%d stderr=%q, want 1 and %q", code, stderr.String(), want)
	}
	if _, err := os.Stat(filepath.Join(cwd, "tmp")); !os.IsNotExist(err) {
		t.Fatalf("chat read left a cwd-relative tmp/ after a resolve failure: err=%v", err)
	}
}

// steppingClock advances its fake time on every Sleep, so a poll loop runs to
// its deadline without real sleeping; onSleep sees the time after each step.
type steppingClock struct {
	*clock.Fake
	onSleep func(now time.Time)
}

func (c *steppingClock) Sleep(_ context.Context, d time.Duration) error {
	c.Advance(d)
	if c.onSleep != nil {
		c.onSleep(c.Now())
	}
	return nil
}

// answered is the transcript text of the assistant's answer reply: the
// typed prompt names the reply too, so only this marks the turn as ended.
func answered(reply string) string { return `"text":"` + reply + `"` }
