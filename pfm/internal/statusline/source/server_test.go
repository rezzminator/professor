package source

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/filelock"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// sharedLog is a log its server and the test use at once.
type sharedLog struct {
	mu   sync.Mutex
	body bytes.Buffer
}

func (log *sharedLog) Write(line []byte) (int, error) {
	log.mu.Lock()
	defer log.mu.Unlock()
	return log.body.Write(line)
}

func (log *sharedLog) String() string {
	log.mu.Lock()
	defer log.mu.Unlock()
	return log.body.String()
}

func testServer(t *testing.T, fake *clock.Fake) (Server, *sharedLog) {
	t.Helper()
	log := &sharedLog{}
	script := &scripted{fetch: func(context.Context, int) (any, error) { return "main", nil }}
	return Server{
		Daemon: NewDaemon([]Source{script.source()}, fake, log), Clock: fake, Log: log,
		Socket:   filepath.Join(testjail.ShortRoot(t), "state", "s.sock"),
		Managed:  func() bool { return false },
		Replaced: func() (bool, error) { return false, nil },
		Continue: func(*net.UnixListener) error { return errors.New("no exec here") },
	}, log
}

func TestServerLeavesWithTheCodeItsReasonCarries(t *testing.T) {
	yes := func() bool { return true }
	const stayed = "pfm internal statusline-source: cannot go on, leaving for the next daemon: no exec here\n"
	for _, tc := range []struct {
		name   string
		change func(server *Server)
		ticked func(server Server) // run on the first look at the binary
		code   int
		after  time.Duration
		log    string
	}{
		{name: "binary replaced", change: func(s *Server) { s.Replaced = func() (bool, error) { return true, nil } }, code: 75, after: time.Second, log: "pfm internal statusline-source: own executable was replaced by a new build; going on as it\n" + stayed},
		{name: "told to stop while going on as the new build", change: func(s *Server) {
			s.Replaced = func() (bool, error) { return true, nil }
			s.Continue = func(*net.UnixListener) error { return context.Canceled }
		}, after: time.Second, log: "pfm internal statusline-source: own executable was replaced by a new build; going on as it\n"},
		{name: "config changed", change: func(s *Server) { s.Reconfigured = func() bool { return true } }, code: 75, after: time.Second, log: "pfm internal statusline-source: the config changed; starting over to read it\n" + stayed},
		{name: "socket gone", ticked: func(s Server) { _ = os.Remove(s.Socket) }, code: 75, after: time.Second, log: "pfm internal statusline-source: own socket is gone; leaving so the next daemon binds it\n"},
		{name: "detached and a service took over", change: func(s *Server) { s.Detached, s.Managed = true, yes }, after: time.Second, log: "pfm internal statusline-source: a service manages the daemon now; leaving it the socket\n"},
		{name: "detached and nobody asks", change: func(s *Server) { s.Detached = true }, after: forgetAfter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := clock.NewFake(epoch)
			server, log := testServer(t, fake)
			if tc.change != nil {
				tc.change(&server)
			}
			if tc.ticked != nil {
				server.Replaced = func() (bool, error) { tc.ticked(server); return false, nil }
			}
			code := -1
			testwait.Drive(t, "the server leaving", fake, func() { code = server.Run(context.Background()) })
			if after := fake.Now().Sub(epoch); code != tc.code || after != tc.after || log.String() != tc.log {
				t.Fatalf("left with %d after %s, log %q; want %d after %s, log %q",
					code, after, log.String(), tc.code, tc.after, tc.log)
			}
		})
	}
}

func TestOneServerHoldsTheSocketAndAServiceWaitsForIt(t *testing.T) {
	fake := clock.NewFake(epoch)
	server, log := testServer(t, fake)
	if err := os.MkdirAll(filepath.Dir(server.Socket), 0o700); err != nil {
		t.Fatal(err)
	}
	lock, held, err := filelock.Take("lock", server.Socket+".lock")
	if err != nil || !held {
		t.Fatalf("hold the lock: %t, %v", held, err)
	}
	second := server
	second.Detached = true
	if code := second.Run(context.Background()); code != 0 {
		t.Fatalf("a detached server beside another left with %d, want 0", code)
	}
	if _, err := os.Stat(server.Socket); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a detached server beside another bound the socket: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- server.Run(ctx) }()
	testwait.Until(t, "the service waiting", func() (bool, string) { return fake.Pending() == 1, log.String() })
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	fake.Advance(tick)
	testwait.Until(t, "the service serving", func() (bool, string) {
		_, err := os.Stat(server.Socket)
		return err == nil, log.String()
	})
	cancel()
	if code, _ := testwait.Receive(t, "the service leaving", done); code != 0 {
		t.Fatalf("cancelled service left with %d, want 0; log %q", code, log.String())
	}
	if got, want := log.String(), "pfm internal statusline-source: another daemon is running; waiting for it to leave\n"; got != want {
		t.Fatalf("log = %q, want %q", got, want)
	}
}

// The socket outlives the last fetch, so the lock is free once it is gone: a
// daemon started on the first refused ask finds no other in its way.
func TestServerAnswersUntilItsLastFetchEnded(t *testing.T) {
	fake := clock.NewFake(epoch)
	server, _ := testServer(t, fake)
	started, ended, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	script := &scripted{fetch: func(ctx context.Context, _ int) (any, error) {
		close(started)
		<-ctx.Done()
		close(ended)
		<-release
		return nil, ctx.Err()
	}}
	server.Daemon = NewDaemon([]Source{script.source()}, fake, server.Log)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- server.Run(ctx) }()
	reader := &Reader{Socket: server.Socket, Warn: &bytes.Buffer{}, Start: func() error { return nil }}
	testwait.Until(t, "the socket answering", func() (bool, string) {
		_, err := reader.Ask("git", "/repo")
		return err == nil, "not listening"
	})
	testwait.Receive(t, "the asked fetch starting", started) // one cancelled before it starts never runs
	cancel()
	testwait.Receive(t, "the leaving server ending its fetch", ended)
	if _, err := reader.Ask("git", "/repo"); err != nil {
		t.Errorf("ask while the last fetch ends: %v, want an answer", err)
	}
	close(release)
	testwait.Receive(t, "the server leaving", done)
}

func TestServerAnswersEachLineAndRefusesWhatIsNoRequest(t *testing.T) {
	fake := clock.NewFake(epoch)
	server, _ := testServer(t, fake)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- server.Run(ctx) }()
	var connection net.Conn
	testwait.Until(t, "the socket answering", func() (bool, string) {
		var err error
		connection, err = net.Dial("unix", server.Socket)
		return err == nil, "not listening"
	})
	info, err := os.Stat(server.Socket)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v, err %v; want 0600", info.Mode().Perm(), err)
	}
	if _, err := io.WriteString(connection, "not json\n{\"source\":\"nope\",\"key\":\"k\"}\n"); err != nil {
		t.Fatal(err)
	}
	const want = `{"source":"","key":"","value":null,"error":"unreadable request: invalid character 'o' in literal null (expecting 'u')","tookMs":0,"fails":0}` + "\n" +
		`{"source":"nope","key":"k","value":null,"error":"unknown source \"nope\"","tookMs":0,"fails":0}` + "\n"
	got := make([]byte, len(want))
	if _, err := io.ReadFull(connection, got); err != nil || string(got) != want {
		t.Fatalf("answers = %q, err %v; want %q", got, err, want)
	}
	if err := connection.Close(); err != nil {
		t.Fatal(err)
	}
	cancel()
	testwait.Receive(t, "the server leaving", done)
}
