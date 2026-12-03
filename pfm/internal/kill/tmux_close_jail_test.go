//go:build jail

package kill

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/creack/pty"

	"github.com/rezzminator/professor/pfm/internal/exitclose"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// TestTmuxCloseHandsAttachedTerminalsTheCloseStatus runs both closes on a real
// tmux server: a kill (KillServerIfSolePane) and an engine's full-close end
// (exitclose.TmuxCloseArgs) make the `tmux attach` a terminal's shell ran
// exit with exitclose.CloseStatus; with no client attached both still run,
// and the end's close leaves the engine's pane to finish under the
// destroy-unattached a launcher's attach sets.
func TestTmuxCloseHandsAttachedTerminalsTheCloseStatus(t *testing.T) {
	testjail.TmuxServer(t)
	for _, tc := range []struct {
		name     string
		kill     bool
		attached bool
	}{
		{name: "kill with a terminal attached", kill: true, attached: true},
		{name: "kill with none attached", kill: true},
		{name: "full-close end with a terminal attached", attached: true},
		{name: "full-close end with none attached"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jail := newKillTmuxJail(t)
			socket := "cc-close"
			jail.sockets = append(jail.sockets, socket)
			start := append(
				[]string{"-f", "/dev/null", "-L", socket, "new-session", "-d", "-s", "chat"},
				testwait.HoldArgv()...)
			if output, err := jail.command(start...).CombinedOutput(); err != nil {
				t.Fatalf("start the chat server: %v: %s", err, output)
			}
			pane := jail.display(t, socket, "#{pane_id}")
			var exited chan int
			if tc.attached {
				exited = jail.attach(t, socket)
				testwait.Until(t, "the terminal attached", func() (bool, string) {
					state := jail.display(t, socket, "#{session_attached}")
					return state == "1" ||
							len(exited) != 0, fmt.Sprintf(
							"session_attached=%s, attach ended=%t",
							state,
							len(exited) != 0,
						)
				})
				// A launcher's nested attach sets this; the end's close must not let it kill the engine.
				if output, err := jail.command("-L", socket, "set-option", "-t", "chat", "destroy-unattached", "on").
					CombinedOutput(); err != nil {
					t.Fatalf("set destroy-unattached: %v: %s", err, output)
				}
			}
			if tc.attached && len(exited) != 0 {
				t.Fatalf("the attach ended with status %d before the close", <-exited)
			}
			if tc.kill {
				killer := TmuxKiller{}
				if err := killer.KillServerIfSolePane(
					context.Background(),
					filepath.Join(jail.tmuxDir, socket),
					pane,
				); err != nil {
					t.Fatal(err)
				}
			} else if output, err := jail.command(append([]string{"-L", socket}, exitclose.TmuxCloseArgs(pane)...)...).
				CombinedOutput(); err != nil {
				t.Fatalf("close: %v: %s", err, output)
			}
			if tc.attached {
				status, _ := testwait.Receive(t, "the attach exited", exited)
				if status != exitclose.CloseStatus {
					t.Fatalf("attach exited %d, want %d", status, exitclose.CloseStatus)
				}
			}
			alive := jail.command("-L", socket, "has-session", "-t", "chat").Run() == nil
			if alive == tc.kill {
				t.Fatalf("chat server alive=%t after the close, want %t", alive, !tc.kill)
			}
		})
	}
}

// display is one tmux format of the chat's session on socket.
func (jail *killTmuxJail) display(t *testing.T, socket, format string) string {
	t.Helper()
	output, err := jail.command("-L", socket, "display-message", "-p", "-t", "chat", format).CombinedOutput()
	if err != nil {
		t.Fatalf("display %s: %v: %s", format, err, output)
	}
	return strings.TrimSpace(string(output))
}

// attach runs `tmux attach` on a terminal of its own, as a shell in a pane
// does, and sends its exit status once it ends.
func (jail *killTmuxJail) attach(t *testing.T, socket string) chan int {
	t.Helper()
	client := jail.command("-L", socket, "attach", "-t", "chat")
	client.Env = append(client.Env, "TERM=xterm-256color") // a client refuses a terminal it cannot name
	terminal, err := pty.StartWithAttrs(client, &pty.Winsize{Rows: 24, Cols: 80},
		&syscall.SysProcAttr{Setsid: true, Setctty: true})
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	exited := make(chan int, 1)
	go func() {
		_, _ = io.Copy(io.Discard, terminal) // ends in EIO once the client closes its side
		err := client.Wait()
		var exit *exec.ExitError
		switch {
		case err == nil:
			exited <- 0
		case errors.As(err, &exit):
			exited <- exit.ExitCode()
		default:
			exited <- -1
		}
		_ = terminal.Close()
	}()
	t.Cleanup(func() { _ = client.Process.Kill() })
	return exited
}
