package deps

import (
	"context"
	"net"
	"syscall"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

// DialUnix opens a client connection to the unix socket at path, the one door
// a local socket client (the Herdr reporter) crosses instead of net.Dialer.
func DialUnix(ctx context.Context, path string, timeout time.Duration) (net.Conn, error) {
	dialer := net.Dialer{Timeout: clock.DialBound(timeout)}
	return dialer.DialContext(ctx, "unix", path)
}

// ListenUnixOwnerOnly binds the unix socket at path with mode 0600 from the
// bind on, so no other user ever connects. The umask it sets for the bind is
// the whole process's: call it before the process writes files of its own.
func ListenUnixOwnerOnly(path string) (*net.UnixListener, error) {
	previous := syscall.Umask(0o177)
	defer syscall.Umask(previous)
	return net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
}
