//go:build jail

package chat

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func TestAmbientClaudeSplitSelfRetainsItsExactPane(t *testing.T) {
	testjail.TmuxServer(t)
	root := testjail.Fleet(t)
	const (
		first  = "a1111111-1111-4111-8111-111111111111"
		second = "b2222222-2222-4222-8222-222222222222"
	)
	seedClaudeChat(t, root, first, assistantSaid("first"))
	seedClaudeChat(t, root, second, assistantSaid("second"))
	tmuxDir := filepath.Join(root, "tmux-"+fmt.Sprint(os.Getuid()))
	if err := os.MkdirAll(tmuxDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(paths.EnvTmuxDir, tmuxDir)
	t.Setenv("TMUX_TMPDIR", root)
	socket := filepath.Join(tmuxDir, "cc-new-review-split")
	runTmux := func(args ...string) {
		t.Helper()
		command := exec.Command("tmux", append([]string{"-S", socket}, args...)...)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, output)
		}
	}
	runTmux("-f", "/dev/null", "new-session", "-d", "-s", "cc-new-review-split", testwait.Hold)
	t.Cleanup(func() { _ = exec.Command("tmux", "-S", socket, "kill-server").Run() })
	runTmux("split-window", "-d", "-t", "cc-new-review-split", testwait.Hold)
	for pane, id := range map[string]string{"%0": first, "%1": second} {
		transcript := filepath.Join(root, "claude", "project", id+".jsonl")
		if err := os.WriteFile(
			filepath.Join(root, "sid", "cc-new-review-split."+pane),
			[]byte(transcript+"\n"),
			0o600,
		); err != nil {
			t.Fatal(err)
		}
	}
	seedCallerPaneAncestry(t, root, socket, "%1")
	t.Setenv("TMUX", socket+",1,0")
	t.Setenv("TMUX_PANE", "%1")
	t.Setenv(resolve.ClaudeSessionEnv, second)
	t.Setenv(resolve.CodexThreadEnv, "")
	self, err := Target(context.Background(), "self", nil)
	if err != nil {
		t.Fatal(err)
	}
	if self.ID != second || self.Socket != "cc-new-review-split" || self.Pane != "%1" || !self.Live {
		t.Fatalf("split self = %+v, want second transcript on exact pane %%1", self)
	}
}

func TestAmbientSelfWithoutExportedIDEnrichesFromItsExactSocket(t *testing.T) {
	testjail.TmuxServer(t)
	root := testjail.Fleet(t)
	t.Setenv(resolve.ClaudeSessionEnv, "")
	t.Setenv(resolve.CodexThreadEnv, "")
	const id = "b1111111-1111-4111-8111-111111111111"
	seedClaudeChat(t, root, id, assistantSaid("answer"))
	tmuxDir := filepath.Join(root, "tmux-"+fmt.Sprint(os.Getuid()))
	if err := os.MkdirAll(tmuxDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(paths.EnvTmuxDir, tmuxDir)
	t.Setenv("TMUX_TMPDIR", root)
	socket := filepath.Join(tmuxDir, "cc-new-review")
	command := exec.Command(
		"tmux", "-S", socket, "-f", "/dev/null",
		"new-session", "-d", "-s", "cc-new-review", testwait.Hold,
	)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("start tmux: %v: %s", err, output)
	}
	t.Cleanup(func() { _ = exec.Command("tmux", "-S", socket, "kill-server").Run() })
	transcriptPath := filepath.Join(root, "claude", "project", id+".jsonl")
	if err := os.WriteFile(
		filepath.Join(root, "sid", "cc-new-review.%0"),
		[]byte(transcriptPath+"\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	seedCallerPaneAncestry(t, root, socket, "%0")
	t.Setenv("TMUX", socket+",1,0")
	t.Setenv("TMUX_PANE", "%0")
	self, err := Target(context.Background(), "self", nil)
	if err != nil || self.ID != id || self.Path != transcriptPath || self.Pane != "%0" {
		t.Fatalf("Target(self) = %+v err=%v, want enriched exact pane and transcript", self, err)
	}
}

// The test process runs outside tmux; its jailed process table models the shell
// ancestry that a real tool shell in this fixture pane would have.
func seedCallerPaneAncestry(t *testing.T, root, socket, pane string) {
	t.Helper()
	output, err := exec.Command("tmux", "-S", socket, "display-message", "-p", "-t", pane, "#{pane_pid}").Output()
	if err != nil {
		t.Fatalf("read fixture pane pid: %v", err)
	}
	parent, err := strconv.Atoi(strings.TrimSpace(string(output)))
	if err != nil {
		t.Fatalf("parse fixture pane pid: %v", err)
	}
	for pid, ppid := range map[int]int{os.Getpid(): parent, parent: 1} {
		dir := filepath.Join(root, "proc", strconv.Itoa(pid))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		stat := fmt.Sprintf("%d (fixture) S %d 1 1 0 -1 0 0 0 0 0 0 0 0 0 0 0 20 0 1\n", pid, ppid)
		if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "environ"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
