//go:build jail

package main

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/link"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// TestChatLSScopesByRepositoryNotByPathPrefix pins `pfm chat ls`'s repo scope
// to the chat's repository: a seat an orchestrator started in a linked
// worktree lists from the repo root, and from another repository it is only
// counted in the "+N live in other dirs" footer.
func TestChatLSScopesByRepositoryNotByPathPrefix(t *testing.T) {
	fixture := testjail.GitRepoWithWorktrees(t, deps.RealRunner{}, "acme")
	newKillCLIJail(t)
	const seat = "worktree-seat"
	serveCrosschat(t, func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		rows := []any{}
		if !strings.Contains(call.Args, `"killed"`) {
			rows = append(rows, map[string]any{
				"name": seat, "session_id": "s1", "engine": "claude", "state": "idle", "directory": fixture.Outer,
			})
		}
		return chatrouter.FakeAnswer{JSON: map[string]any{"chats": rows}}
	})

	list := func(dir string) string {
		t.Helper()
		t.Chdir(dir)
		var stdout, stderr bytes.Buffer
		if code := run([]string{"chat", "ls"}, &stdout, &stderr); code != 0 {
			t.Fatalf("chat ls from %s code=%d stdout=%q stderr=%q", dir, code, stdout.String(), stderr.String())
		}
		return stdout.String()
	}
	if got := list(fixture.Repo); !strings.Contains(got, seat) {
		t.Fatalf("chat ls from the repo root omits the worktree seat %q:\n%s", seat, got)
	}
	var jsonOut, jsonErr bytes.Buffer
	if code := run([]string{"chat", "ls", "--json"}, &jsonOut, &jsonErr); code != 0 {
		t.Fatalf("chat ls --json code=%d stderr=%q", code, jsonErr.String())
	}
	var listing struct{ Chats []link.Chat }
	if err := json.Unmarshal(jsonOut.Bytes(), &listing); err != nil {
		t.Fatalf("chat ls --json printed %q: %v", jsonOut.String(), err)
	}
	if len(listing.Chats) != 1 || listing.Chats[0].Address != "s1" {
		t.Fatalf("chat ls --json = %+v, want the one seat addressed by its session id %q", listing.Chats, "s1")
	}
	if got := list(fixture.Other); strings.Contains(got, seat) ||
		!strings.Contains(got, "(+1 live in other dirs") {
		t.Fatalf("chat ls from another repository = %q, want the seat counted as elsewhere", got)
	}

	// A working directory pfm cannot name has no repository to scope to: ls lists every repo and says so.
	testjail.ChdirUnnamable(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"chat", "ls"}, &stdout, &stderr); code != 0 {
		t.Fatalf(
			"chat ls from an unnamable directory code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String(),
		)
	}
	if got := stdout.String(); !strings.HasPrefix(got, "live chats everywhere (") || !strings.Contains(got, seat) {
		t.Fatalf("chat ls from an unnamable directory stdout = %q, want every repo listed with %q", got, seat)
	}
	if got := stderr.String(); !strings.HasPrefix(got, "pfm chat ls: read the current directory: ") ||
		!strings.HasSuffix(got, "; listing every repo\n") {
		t.Fatalf("chat ls from an unnamable directory stderr = %q, want the fallback named", got)
	}
}

// TestChatLSReapEndsAnAbandonedEmptyServer: a pfm chat server left running with no session is ended by
// `chat ls --reap`, while a server under a name pfm does not own and one with a live pane are never touched.
func TestChatLSReapEndsAnAbandonedEmptyServer(t *testing.T) {
	testjail.TmuxServer(t)
	newKillCLIJail(t)
	t.Setenv("PFM_TEST_PROBE_SOCKETS", "1")
	const empty, foreign, live = "probe-abandoned-empty", "work-empty", "probe-live-pane"
	for _, socket := range []string{empty, foreign, live} {
		if output, err := exec.Command(
			"tmux", "-L", socket, "-f", "/dev/null", "new-session", "-d", "-s", "only", testwait.Hold,
		).CombinedOutput(); err != nil {
			t.Fatalf("start tmux server %q: %v: %s", socket, err, output)
		}
		t.Cleanup(func() { _ = exec.Command("tmux", "-L", socket, "kill-server").Run() })
	}
	for _, socket := range []string{empty, foreign} {
		runTmuxOutput(t, socket, "set-option", "-g", "exit-empty", "off")
		runTmuxOutput(t, socket, "kill-session", "-t", "only")
	}
	t.Chdir(t.TempDir())

	var stdout, stderr bytes.Buffer
	if code := run([]string{"chat", "ls", "--reap"}, &stdout, &stderr); code != 0 {
		t.Fatalf("chat ls --reap code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if got := stdout.String(); !strings.Contains(got, empty+" (pid ") || !strings.Contains(got, "ended by SIGTERM") ||
		strings.Contains(got, foreign) || strings.Contains(got, live) {
		t.Fatalf("chat ls --reap stdout = %q, want only %s ended by SIGTERM", got, empty)
	}
	if output, err := exec.Command("tmux", "-L", empty, "list-sessions").CombinedOutput(); err == nil {
		t.Fatalf("the reaped server still answers: %s", output)
	}
	runTmuxOutput(t, foreign, "display-message", "-p", "#{pid}")
	runTmuxOutput(t, live, "list-panes", "-a")
}
