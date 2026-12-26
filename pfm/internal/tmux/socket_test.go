package tmux

import (
	"context"
	"testing"
)

// TestSocketCommandAddressesItsSocket: Dir joins a bare socket name; a Dir-less
// Socket leaves a full path unchanged.
func TestSocketCommandAddressesItsSocket(t *testing.T) {
	ctx := WithClientRunner(context.Background(), fakeTmux(0))
	for _, tc := range []struct{ dir, socket, want string }{
		{"/run/user/1000/pfm-tmux", "cc-1-2-3", "-S /run/user/1000/pfm-tmux/cc-1-2-3 list-panes -a "},
		{"", "/run/user/1000/pfm-tmux/cc-9-9-9", "-S /run/user/1000/pfm-tmux/cc-9-9-9 list-panes -a "},
	} {
		output, err := Socket{Binary: Binary, Dir: tc.dir}.Command(ctx, tc.socket, "list-panes", "-a").Output()
		if err != nil || string(output) != tc.want {
			t.Errorf("Dir %q Command(%q) = %q, %v; want %q", tc.dir, tc.socket, output, err, tc.want)
		}
	}
}

// TestSocketKillPaneAndKillServer: each succeeds on a clean exit, and a real
// failure (the target pane already gone) is never swallowed.
func TestSocketKillPaneAndKillServer(t *testing.T) {
	socket := Socket{Binary: Binary}
	ctx := WithClientRunner(context.Background(), fakeTmux(0))
	if err := socket.KillPane(ctx, "/sockets/cc-1", "%7"); err != nil {
		t.Fatalf("KillPane() = %v", err)
	}
	if err := socket.KillServer(ctx, "/sockets/cc-1"); err != nil {
		t.Fatalf("KillServer() = %v", err)
	}
	failing := WithClientRunner(context.Background(), fakeTmux(1))
	if err := socket.KillPane(failing, "/sockets/cc-1", "%7"); err == nil {
		t.Fatal("KillPane() succeeded against a tmux that exited non-zero")
	}
}
