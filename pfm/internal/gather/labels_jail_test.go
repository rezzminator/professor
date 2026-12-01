//go:build jail

package gather

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// The claude half of window naming against a REAL tmux server on a scratch
// socket: a pane rendering a 🔖 statusline, captured and converged the way a
// picker run does it. The table tests prove the rules; this proves the two
// tmux calls behind them — capture-pane and rename-window — actually work
// together on a live server.
func TestClaudeWindowNameConvergesOnARealServer(t *testing.T) {
	testjail.TmuxServer(t)
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	jail := newTmuxJail(t)
	const socket = "cc-1800000001-42-1"
	// The pane paints a statusline and then holds: a chat's label lives on
	// its own screen and nowhere else.
	command := jail.command(
		"-f", "/dev/null", "-L", socket,
		"new-session", "-d", "-s", socket, "-n", "zsh",
		"printf '🥇 acct  🔖 FLEET_LABEL │ 42%%\\n'; "+testwait.Hold,
	)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("start jailed server: %v: %s", err, output)
	}
	jail.sockets = append(jail.sockets, socket)

	tmux := TmuxProbe{TmuxTmpDir: jail.root}
	gatherer, err := New(Dependencies{
		Tmux:       tmux,
		TmuxTmpDir: jail.root,
		CodexName:  func(string) naming.CodexName { return naming.CodexName{} },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// Gather plans from the pane's visible screen, which the pane's shell
	// paints after the server starts.
	testwait.Until(t, socket+" to paint FLEET_LABEL", func() (bool, string) {
		output, err := jail.command("-L", socket, "capture-pane", "-p", "-J", "-t", socket).CombinedOutput()
		return err == nil && strings.Contains(string(output), "FLEET_LABEL"), string(output)
	})

	snapshot, err := gatherer.Gather(ctx)
	if err != nil {
		t.Fatalf("Gather() error = %v", err)
	}
	if len(snapshot.Renames) != 1 {
		t.Fatalf("Gather() planned %#v, want one claude rename", snapshot.Renames)
	}
	rename := snapshot.Renames[0]
	if rename.TargetName != "FLEET_LABEL" {
		t.Fatalf("target name = %q, want FLEET_LABEL", rename.TargetName)
	}
	if err := tmux.RenameWindow(ctx, rename); err != nil {
		t.Fatalf("RenameWindow() error = %v", err)
	}

	output, err := jail.command(
		"-L", socket, "list-windows", "-F", "#{window_name}",
	).Output()
	if err != nil {
		t.Fatalf("read back the window name: %v", err)
	}
	if got := strings.TrimSpace(string(output)); got != "FLEET_LABEL" {
		t.Fatalf("window name = %q, want FLEET_LABEL", got)
	}

	// Converged: a second pass has nothing left to do, so the picker does not
	// rename the same window on every refresh.
	snapshot, err = gatherer.Gather(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Renames) != 0 {
		t.Fatalf("a converged window was renamed again: %#v", snapshot.Renames)
	}
}
