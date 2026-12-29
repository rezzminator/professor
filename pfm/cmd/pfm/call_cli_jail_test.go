//go:build jail

package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// A call names a closed chat by its transcript's path or by words said in it, once no chat answers to that.
func TestChatCallFindsASessionByItsTranscript(t *testing.T) {
	const id = "55555555-2222-4333-8444-555555555555"
	_, transcript := resumeLadderJail(t, id)
	statedTestSender(t)
	for _, target := range []string{transcript, "distinctive transcript sentence for the resume ladder"} {
		asked := serveCrosschat(t, func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
			if !strings.Contains(call.Args, `["`+id) {
				return noSuchChat
			}
			return chatrouter.FakeAnswer{JSON: map[string]any{"to": id, "delivery": "queued", "reason": "it is closed"}}
		})
		var stdout, stderr bytes.Buffer
		code := run([]string{"chat", "call", target, "hi"}, &stdout, &stderr)
		if code != 0 || stdout.String() != "queued to "+id+": it is closed\n" || stderr.String() != "" {
			t.Errorf("call %q = %d, stdout %q, stderr %q, asked %q; want the message queued for %s",
				target, code, stdout.String(), stderr.String(), asked(), id)
		}
	}
}

// resumeLadderJail stages a jail holding one dormant Claude transcript, id,
// whose first user turn is the resume ladder's distinctive sentence.
func resumeLadderJail(t *testing.T, id string) (home, transcript string) {
	t.Helper()
	root := testjail.ShortRoot(t)
	home = filepath.Join(root, "home")
	project := filepath.Join(root, "claude", "project")
	for _, directory := range []string{
		home, project, filepath.Join(root, "tmux"),
		filepath.Join(root, "codex"), filepath.Join(root, "proc"),
	} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	claudeBinary := filepath.Join(home, ".local", "bin", "claude")
	if err := os.MkdirAll(filepath.Dir(claudeBinary), 0o700); err != nil {
		t.Fatal(err)
	}
	const registryStub = "#!/bin/sh\n" +
		"if [ \"$1\" = agents ] && [ \"$2\" = --json ]; then\n" +
		"  printf '[]\\n'\n" +
		"else\n  exit 2\nfi\n"
	if err := testjail.WriteExecutable(claudeBinary, []byte(registryStub), 0o700); err != nil {
		t.Fatal(err)
	}
	transcript = filepath.Join(project, id+".jsonl")
	line := fmt.Sprintf(
		`{"type":"user","uuid":"aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee","sessionId":%q,"cwd":"/jail/project","version":"1","gitBranch":"","timestamp":"2026-08-16T00:00:00.000Z","message":{"role":"user","content":"distinctive transcript sentence for the resume ladder"}}`+"\n",
		id,
	)
	if err := os.WriteFile(transcript, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("TMUX", "")
	t.Setenv("PFM_HOME", home)
	t.Setenv("PFM_CACHE_DB", filepath.Join(root, "pfm-cache.db"))
	t.Setenv("PFM_STATE_DB", filepath.Join(root, "shared.db"))
	t.Setenv("PFM_SID_DIR", filepath.Join(root, "sid"))
	t.Setenv("PFM_CLAUDE_ROOTS", filepath.Join(root, "claude"))
	t.Setenv("PFM_CODEX_ROOT", filepath.Join(root, "codex"))
	t.Setenv("PFM_TMUX_DIR", filepath.Join(root, "tmux"))
	t.Setenv("PFM_PROC_ROOT", filepath.Join(root, "proc"))
	return home, transcript
}

// deadCodexRollout gives resumeLadderJail a Codex home (the machine config's one Codex account) holding the
// rollout of a Codex chat that ended before its first turn: a dead native seat lists only while its transcript
// exists, so the registry keeps this one as a dead chat with nothing to resume or read.
func deadCodexRollout(t *testing.T, transcript, id string) {
	t.Helper()
	root := filepath.Dir(filepath.Dir(filepath.Dir(transcript)))
	home := filepath.Join(root, "codex")
	t.Setenv("PFM_CONFIG", writeConfigFixture(t, root, `{"version":2,"codex":{"homes":[{"id":1,"home":"`+home+`"}]}}`))
	rollout := filepath.Join(home, "sessions", "2030", "01", "02", "rollout-2030-01-02T03-04-05-"+id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(rollout), 0o700); err != nil {
		t.Fatal(err)
	}
	meta := `{"type":"session_meta","payload":{"id":"` + id + `","thread_source":"user","cwd":"/jail/project"}}` + "\n"
	if err := os.WriteFile(rollout, []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A refused call says which argument is wrong, never only the usage text.
func TestChatCallRefusalsNameTheirReason(t *testing.T) {
	path := filepath.Join(t.TempDir(), "message.txt")
	if err := os.WriteFile(path, []byte("body"), 0o600); err != nil {
		t.Fatal(err)
	}
	usage := "usage: pfm chat call [--force-now] [--then STEER]... [--file PATH] [--allow-unsigned] <target> <message>\n       pfm chat call [flags] --to TARGET[,TARGET...] [--to TARGET]... <message>\n       several targets are a broadcast: delivered in parallel, one report per target,\n       exit 0 only when every target took it\n       `/compact` is refused here — pfm never types a compaction\n"
	both, noMessage, noTarget := "pfm chat call: --file and a message argument both given; pass one\n", "pfm chat call: no message given; pass <message> or --file PATH\n", "pfm chat call: no target chat given\n"
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--file", path, "target", "inline body"}, both},
		{[]string{"target", "--file", path, "inline body"}, both},
		{[]string{"--file", path, "target", "--file", path}, "pfm chat call: --file given twice\n"},
		{[]string{"target"}, noMessage},
		{[]string{}, noTarget},
		{[]string{"--to", " , ", "body"}, noTarget},
		{[]string{"--to", "a,b"}, noMessage},
		{[]string{"--to", "a", "--file", path, "inline body"}, both},
	} {
		var stdout, stderr bytes.Buffer
		code := run(append([]string{"chat", "call"}, tc.args...), &stdout, &stderr)
		if code != 2 || stderr.String() != tc.want+usage {
			t.Errorf("%q: exit=%d stderr = %q, want %q", tc.args, code, stderr.String(), tc.want+usage)
		}
	}
}

// A broadcast starts every delivery before any finishes, reports in the order
// given, and exits 0 only when every target took the message.
func TestBroadcastHeadlessCallRunsInParallelAndReportsInOrder(t *testing.T) {
	targets := []string{"a", "b", "c"}
	var started sync.WaitGroup
	started.Add(len(targets))
	deliver := func(target string, stdout, stderr io.Writer) int {
		started.Done()
		started.Wait() // deadlocks unless every delivery runs at once
		if target == "b" {
			fmt.Fprintln(stderr, "no such chat b")
			return codeUnknownChat
		}
		fmt.Fprintln(stdout, "called LIVE "+target)
		return 0
	}
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- broadcastHeadlessCall(targets, deliver, &stdout, &stderr) }()
	if code, _ := testwait.Receive(t, "broadcast to run every delivery at once", done); code != codeUndelivered {
		t.Fatalf("exit=%d, want %d", code, codeUndelivered)
	}
	if want := "=== a: delivered\ncalled LIVE a\n=== c: delivered\ncalled LIVE c\n"; stdout.String() != want {
		t.Fatalf("stdout=%q, want %q", stdout.String(), want)
	}
	if want := "=== b: FAILED (exit 4)\nno such chat b\n" +
		"pfm chat call: broadcast delivered 2/3; not delivered: b\n"; stderr.String() != want {
		t.Fatalf("stderr=%q, want %q", stderr.String(), want)
	}
	stdout.Reset()
	stderr.Reset()
	all := func(target string, stdout, _ io.Writer) int { fmt.Fprintln(stdout, target); return 0 }
	if code := broadcastHeadlessCall([]string{"a", "b"}, all, &stdout, &stderr); code != 0 ||
		!strings.HasSuffix(stdout.String(), "broadcast delivered 2/2\n") || stderr.Len() != 0 {
		t.Fatalf("all delivered exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}
