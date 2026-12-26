package deps

import (
	"context"
	"errors"
	"net"
	"os"
	"syscall"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

// unixNetwork names the socket family of every address here.
const unixNetwork = "unix"

// DialUnix opens a client connection to the unix socket at path, the one door
// a local socket client (the Herdr reporter) crosses instead of net.Dialer.
func DialUnix(ctx context.Context, path string, timeout time.Duration) (net.Conn, error) {
	dialer := net.Dialer{Timeout: clock.DialBound(timeout)}
	return dialer.DialContext(ctx, unixNetwork, path)
}

// ProbeUnix reports whether a server listens on the unix socket at path: DialUnix's own answer, its
// connection closed at once. A kernel's immediate answer (connected, refused, no such file) costs
// one connect() and no poller or goroutine; every other answer is DialUnix's.
func ProbeUnix(ctx context.Context, path string, timeout time.Duration) error {
	switch err := connectUnixOnce(path); {
	case err == nil:
		return nil
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ENOENT):
		return &net.OpError{
			Op: "dial", Net: unixNetwork, Addr: &net.UnixAddr{Name: path, Net: unixNetwork},
			Err: os.NewSyscallError("connect", err),
		}
	}
	connection, err := DialUnix(ctx, path, timeout)
	if err != nil {
		return err
	}
	return connection.Close()
}

// connectUnixOnce is one connect() that never waits.
func connectUnixOnce(path string) error {
	syscall.ForkLock.RLock() // no child started meanwhile inherits the descriptor
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return err
	}
	defer func() { _ = syscall.Close(fd) }()
	if err := syscall.SetNonblock(fd, true); err != nil {
		return err
	}
	return syscall.Connect(fd, &syscall.SockaddrUnix{Name: path})
}

// ListenUnixOwnerOnly binds the unix socket at path with mode 0600 from the
// bind on, so no other user ever connects. The umask it sets for the bind is
// the whole process's: call it before the process writes files of its own.
func ListenUnixOwnerOnly(path string) (*net.UnixListener, error) {
	previous := syscall.Umask(0o177)
	defer syscall.Umask(previous)
	return net.ListenUnix(unixNetwork, &net.UnixAddr{Name: path, Net: unixNetwork})
}
