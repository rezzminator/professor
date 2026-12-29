//go:build darwin

package hookentry

import (
	"testing"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func TestSeatHostDarwinForegroundRestore(t *testing.T) {
	if err := seatForeground(-1, 17); err == nil {
		t.Fatal("invalid terminal accepted a foreground process group")
	}
}

// A session leader's end revokes its terminal: the kernel then refuses the watch, and that is the hangup.
func TestSeatTerminalHungUpSeesRevokedTerminal(t *testing.T) {
	master, terminal, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close() }()
	defer func() { _ = terminal.Close() }()
	if hungUp, err := seatTerminalHungUp(int(terminal.Fd())); err != nil || hungUp {
		t.Fatalf("open PTY: hungUp=%v err=%v, want false <nil>", hungUp, err)
	}
	if err := unix.Revoke(terminal.Name()); err != nil {
		t.Fatal(err)
	}
	if hungUp, err := seatTerminalHungUp(int(terminal.Fd())); err != nil || !hungUp {
		t.Fatalf("revoked PTY: hungUp=%v err=%v, want true <nil>", hungUp, err)
	}
	if hungUp, err := seatTerminalHungUp(-1); err == nil || hungUp {
		t.Fatalf("no terminal: hungUp=%v err=%v, want false and the kernel's refusal", hungUp, err)
	}
}
