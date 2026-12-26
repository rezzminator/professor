package gather

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// A socket nothing listens on is a gone server on the kernel's own refusal, with no tmux to time out.
func TestServerPIDOfASocketNothingListensOnIsGone(t *testing.T) {
	directory := testjail.ShortRoot(t)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(directory, "cc-dead"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	pid, err := TmuxProbe{TmuxDir: directory}.ServerPID(context.Background(), "cc-dead")
	if pid != 0 || !errors.Is(err, ErrServerGone) {
		t.Fatalf("ServerPID = %d, %v; want ErrServerGone", pid, err)
	}
}
