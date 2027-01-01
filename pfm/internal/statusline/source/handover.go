package source

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// handOver goes on as the installed build once every accepted ask is answered;
// one that comes meanwhile waits in the socket's queue for the new image.
func (server Server) handOver(listener *net.UnixListener, broken <-chan error, conversations *sync.WaitGroup) error {
	if err := listener.SetDeadline(time.Unix(1, 0)); err != nil {
		return fmt.Errorf("stop accepting: %w", err)
	}
	if err := <-broken; err != nil {
		return err
	}
	conversations.Wait()
	return server.Continue(listener)
}

// listen is the inherited socket while its path stands, else a new one.
func (server Server) listen() (*net.UnixListener, os.FileInfo, error) {
	if server.Inherited == nil {
		return bindSocket(server.Socket)
	}
	own, err := os.Lstat(server.Socket)
	if err == nil {
		return server.Inherited, own, nil
	}
	err = errors.Join(err, server.Inherited.Close())
	server.say(fmt.Sprintf("binding a new socket, the inherited one is gone: %v", err))
	return bindSocket(server.Socket)
}

// bindSocket binds socket for its owner alone, in place of the one a dead
// server left: the caller holds the single-instance lock.
func bindSocket(socket string) (*net.UnixListener, os.FileInfo, error) {
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("remove stale socket: %w", err)
	}
	listener, err := deps.ListenUnixOwnerOnly(socket)
	if err != nil {
		return nil, nil, fmt.Errorf("listen on %s: %w", socket, err)
	}
	own, err := os.Lstat(socket)
	if err != nil {
		return nil, nil, errors.Join(fmt.Errorf("stat own socket: %w", err), listener.Close())
	}
	return listener, own, nil
}

// Continue replaces this process with binary through exec (syscall.Exec),
// under the same pid and arguments, and leaves it the listening socket: an ask
// made meanwhile waits in the kernel for the new image instead of failing. The
// single-instance lock closes with the exec, for the new image to take. It
// returns only when that failed. seen is binary's stamp (binwatch.Image.Stamp)
// when this process decided to go on: the new image counts every later install
// as one it still has to follow, its own exec's included.
func Continue(
	listener *net.UnixListener, binary, seen string, exec func(binary string, argv, env []string) error,
) (err error) {
	file, err := listener.File()
	if err != nil {
		return fmt.Errorf("copy the listening socket: %w", err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if _, err := unix.FcntlInt(file.Fd(), unix.F_SETFD, 0); err != nil {
		return fmt.Errorf("keep the listening socket open: %w", err)
	}
	environ := append(os.Environ(), paths.EnvStatuslineListener+"="+strconv.Itoa(int(file.Fd()))+":"+seen)
	if err := exec(binary, os.Args, environ); err != nil {
		return fmt.Errorf("run %s: %w", binary, err)
	}
	return nil
}

// InheritedListener is the listening socket Continue left this process, nil when it
// was started any other way, and the stamp handed over with it, empty from a
// build that handed none. It clears the variable naming it, which no child
// and no later exec may read as its own.
func InheritedListener(env paths.Env) (listener *net.UnixListener, seen string, err error) {
	text := env.Get(paths.EnvStatuslineListener)
	if text == "" {
		return nil, "", nil
	}
	if err := os.Unsetenv(paths.EnvStatuslineListener); err != nil {
		return nil, "", fmt.Errorf("clear %s: %w", paths.EnvStatuslineListener, err)
	}
	number, seen, _ := strings.Cut(text, ":")
	descriptor, err := strconv.ParseUint(number, 10, 31)
	if err != nil {
		return nil, seen, fmt.Errorf("%s: %w", paths.EnvStatuslineListener, err)
	}
	file := os.NewFile(uintptr(descriptor), "inherited status-line socket")
	inherited, err := net.FileListener(file)
	if err = errors.Join(err, file.Close()); err != nil {
		return nil, seen, fmt.Errorf("%s names descriptor %d: %w", paths.EnvStatuslineListener, descriptor, err)
	}
	socket, ok := inherited.(*net.UnixListener)
	if !ok {
		return nil, seen, errors.Join(
			fmt.Errorf("%s names descriptor %d, no unix socket", paths.EnvStatuslineListener, descriptor),
			inherited.Close(),
		)
	}
	return socket, seen, nil
}
