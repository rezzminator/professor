package tmux

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"time"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// acceptsTimeout bounds one connect(): a unix connect to a dead socket refuses
// at once; the bound is for a server too wedged to accept.
const acceptsTimeout = 200 * time.Millisecond

// Accepts reports, with a connect() and no fork or exec, whether a server is
// still listening on the tmux socket at socketPath. The connection is closed
// at once without speaking the tmux protocol, so the server only sees a client
// come and go. A nil error is a server that answered; any error is a socket
// with nothing behind it (or a path that cannot be reached), which the caller
// reads as "down" — never as a reason to touch the file.
func Accepts(socketPath string) error {
	connection, err := deps.DialUnix(context.Background(), socketPath, acceptsTimeout)
	if err != nil {
		return fmt.Errorf("connect tmux socket %q: %w", socketPath, err)
	}
	if err := connection.Close(); err != nil {
		return fmt.Errorf("close tmux socket %q: %w", socketPath, err)
	}
	return nil
}

// NothingListens asks the kernel, with no tmux process, whether no server can
// be behind socketPath: true only when no file is there, or a socket refuses
// the connect. A connect that succeeds, a file that is no socket, a path past
// the sun_path limit and every other failure are false: the caller asks tmux.
// A context carrying a client runner (WithClientRunner) stands in for the
// server, so the kernel is not asked.
func NothingListens(ctx context.Context, socketPath string) bool {
	// tmux -S "" names no socket of its own, so only tmux can say.
	if socketPath == "" || runnerFrom(ctx) != nil {
		return false
	}
	err := Accepts(socketPath)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		return false
	}
	// Linux refuses a connect to a plain file too.
	info, statErr := os.Stat(socketPath)
	return statErr == nil && info.Mode()&fs.ModeSocket != 0
}
