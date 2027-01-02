package source

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/rezzminator/professor/pfm/internal/binwatch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/filelock"
)

const (
	// tick is how often the daemon looks for due keys and a reason to leave.
	tick = time.Second
	// lineWait bounds one connection's next request line: the longest any
	// client waits for its answer, so a stalled one holds a handover no longer.
	lineWait = 2 * time.Second
)

// Server serves a Daemon on the user's socket. A service's server waits for
// the single-instance lock, so it takes over from a detached one; a detached
// server leaves at once when another holds it.
type Server struct {
	Daemon *Daemon
	Socket string
	// Detached marks a server a render started where no service runs one: it
	// also leaves once a service manages the daemon, or no chat asks any more.
	Detached bool
	Managed  func() bool
	// Replaced reports that an install replaced the running binary.
	Replaced func() (bool, error)
	// Reconfigured reports a config edit the daemon's sources must be rebuilt
	// for; nil never does.
	Reconfigured func() bool
	// Continue makes this process the installed build, serving on the same
	// listening socket; it returns only when that failed, or with
	// context.Canceled when the server was told to stop before it happened.
	Continue func(listener *net.UnixListener) error
	// Inherited is the socket such a predecessor left; nil binds one.
	Inherited *net.UnixListener
	Clock     clock.Clock
	Log       io.Writer
}

// Run serves until ctx ends or the server must leave, and returns the exit
// code: 0 when it is not wanted, binwatch.ExitReplaced when its manager or the
// next render should start another, 1 on a failure. A server whose binary or
// config changed goes on as the installed build and returns only when it cannot.
func (server Server) Run(ctx context.Context) int {
	failed := func(err error) int {
		server.say(err.Error())
		return 1
	}
	if err := os.MkdirAll(filepath.Dir(server.Socket), 0o700); err != nil {
		return failed(fmt.Errorf("create state directory: %w", err))
	}
	lock, err := server.lock(ctx)
	if err != nil {
		return failed(err)
	}
	if lock == nil {
		return 0
	}
	defer func() {
		if err := lock.Close(); err != nil {
			server.say(fmt.Sprintf("release single-instance lock: %v", err))
		}
	}()
	listener, own, err := server.listen()
	if err != nil {
		return failed(err)
	}
	broken := make(chan error, 1)
	var conversations sync.WaitGroup
	go func() { broken <- server.accept(listener, &conversations) }()
	code, outdated, err := server.watch(ctx, own, broken)
	// The fetches end while the socket still answers, so the lock is free the
	// moment it closes: a daemon a render starts then finds no other in its way.
	server.Daemon.Close()
	if outdated {
		if err := server.handOver(listener, broken, &conversations); errors.Is(err, context.Canceled) {
			code = 0
		} else if err != nil {
			server.say(fmt.Sprintf("cannot go on, leaving for the next daemon: %v", err))
		}
	}
	// A socket another server put in this one's place is not ours to unlink.
	listener.SetUnlinkOnClose(server.owns(own))
	if closeErr := listener.Close(); closeErr != nil && err == nil {
		err = fmt.Errorf("close socket %s: %w", server.Socket, closeErr)
	}
	if err != nil {
		return failed(err)
	}
	return code
}

func (server Server) say(line string) {
	fmt.Fprintf(server.Log, "pfm internal %s: %s\n", Verb, line)
}

// lock is the single-instance lock, held for the server's life; nil when
// another server holds it and this one is detached, or ctx ended first.
func (server Server) lock(ctx context.Context) (*os.File, error) {
	for waiting := false; ; waiting = true {
		lock, held, err := filelock.Take("single-instance lock", server.Socket+".lock")
		if err != nil || held {
			return lock, err
		}
		if server.Detached {
			return nil, nil
		}
		if !waiting {
			server.say("another daemon is running; waiting for it to leave")
		}
		if server.Clock.Sleep(ctx, tick) != nil {
			return nil, nil
		}
	}
}

// owns reports that the socket path still names the socket this server bound.
func (server Server) owns(own os.FileInfo) bool {
	current, err := os.Lstat(server.Socket)
	return err == nil && os.SameFile(own, current)
}

// watch ticks the daemon until ctx ends, the listener breaks or the server
// must leave; outdated is that the installed build should go on in its place.
func (server Server) watch(
	ctx context.Context, own os.FileInfo, broken <-chan error,
) (code int, outdated bool, err error) {
	started := server.Clock.Now()
	ticker := server.Clock.NewTicker(tick)
	defer ticker.Stop()
	unread := false
	for {
		select {
		case <-ctx.Done():
			return 0, false, nil
		case err := <-broken:
			return 1, false, err
		case <-ticker.C():
		}
		server.Daemon.Tick()
		replaced, err := server.Replaced()
		if err != nil && !unread {
			server.say(fmt.Sprintf("cannot tell whether an install replaced this binary: %v", err))
		}
		unread = err != nil
		switch {
		case replaced:
			server.say("own executable was replaced by a new build; going on as it")
			return binwatch.ExitReplaced, true, nil
		case server.Reconfigured != nil && server.Reconfigured():
			server.say("the config changed; starting over to read it")
			return binwatch.ExitReplaced, true, nil
		case !server.owns(own):
			server.say("own socket is gone; leaving so the next daemon binds it")
			return binwatch.ExitReplaced, false, nil
		case server.Detached && server.Managed():
			server.say("a service manages the daemon now; leaving it the socket")
			return 0, false, nil
		case server.Detached && server.Daemon.Idle() && server.Clock.Now().Sub(started) >= forgetAfter:
			return 0, false, nil
		}
	}
}

// accept serves connections until the listener closes or handOver stops it.
func (server Server) accept(listener *net.UnixListener, conversations *sync.WaitGroup) error {
	for {
		connection, err := listener.Accept()
		if errors.Is(err, net.ErrClosed) || errors.Is(err, os.ErrDeadlineExceeded) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("accept on %s: %w", server.Socket, err)
		}
		conversations.Go(func() { server.converse(connection) })
	}
}

// converse answers each request line of one connection. A peer that hangs up,
// stalls or sends what is no request ends its own connection alone.
func (server Server) converse(connection net.Conn) {
	defer connection.Close() //nolint:errcheck // the answers are written; the peer may be gone already
	lines := bufio.NewScanner(connection)
	replies := json.NewEncoder(connection)
	for {
		if connection.SetDeadline(clock.Wall().Add(clock.Bound(lineWait))) != nil || !lines.Scan() {
			return
		}
		var request Request
		answer := Answer{}
		if err := json.Unmarshal(lines.Bytes(), &request); err != nil {
			answer.Error = fmt.Sprintf("unreadable request: %v", err)
		} else {
			answer = server.Daemon.Answer(request)
		}
		if replies.Encode(answer) != nil {
			return
		}
	}
}
