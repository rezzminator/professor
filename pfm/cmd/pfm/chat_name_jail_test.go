//go:build jail

package main

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func TestChatNameCallsThroughTheExactLivePaneNotTranscriptUUID(t *testing.T) {
	chat := headless.Chat{
		ID: "thread-not-indexed", Session: "cx-live-socket", Socket: "cx-live-socket", Pane: "%7",
	}
	if got := pfmchat.PaneTarget(chat); got != "%7" {
		t.Fatalf("PaneTarget() = %q", got)
	}
}

func TestCodexSelfRetainsTheFleetMatchedPane(t *testing.T) {
	testjail.TmuxServer(t)
	jail := newKillCLIJail(t)
	socket := "cx-self-pane-" + strconv.Itoa(os.Getpid())
	if output, err := exec.Command(
		"tmux", "-L", socket, "-f", "/dev/null",
		"new-session", "-d", "-s", socket, testwait.Hold,
	).CombinedOutput(); err != nil {
		t.Fatalf("start tmux: %v: %s", err, output)
	}
	t.Cleanup(func() { _ = exec.Command("tmux", "-L", socket, "kill-server").Run() })
	paneOutput, err := exec.Command(
		"tmux", "-L", socket, "list-panes", "-t", socket, "-F", "#{pane_pid}",
	).Output()
	if err != nil {
		t.Fatal(err)
	}
	panePID, err := strconv.Atoi(strings.TrimSpace(string(paneOutput)))
	if err != nil {
		t.Fatal(err)
	}
	if output, splitErr := exec.Command(
		"tmux", "-L", socket, "split-window", "-d", "-t", socket, testwait.Hold,
	).CombinedOutput(); splitErr != nil {
		t.Fatalf("split tmux: %v: %s", splitErr, output)
	}
	const id = "c6666666-6666-4666-8666-666666666666"
	writeFakeProcess(t, jail.procRoot, fakeProcessSpec{
		pid: 90103, parentPID: panePID, comm: "codex",
		cmdline: []string{"/usr/local/bin/codex"},
		environ: map[string]string{"CODEX_THREAD_ID": id}, withFD: true,
	})
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", id)
	named, err := pfmchat.Target(context.Background(), id, nil)
	if err != nil {
		t.Fatal(err)
	}
	self, err := pfmchat.Target(context.Background(), "self", nil)
	if err != nil {
		t.Fatal(err)
	}
	if self.Socket != named.Socket || self.Session != named.Session || self.Pane != named.Pane {
		t.Fatalf("self = %+v, want exact fleet address from %+v", self, named)
	}
}
