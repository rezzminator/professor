package source

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// A daemon that takes the connection and never answers costs a render one
// askWait, however many sources it draws.
func TestReaderWaitsOnAStuckDaemonOncePerRender(t *testing.T) {
	testwait.ExactBounds(t)
	socket := filepath.Join(testjail.ShortRoot(t), "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	reader := &Reader{Socket: socket, Warn: &bytes.Buffer{}, Start: func() error { return nil }}
	_, first := reader.Ask("git", "/repo")
	if !errors.Is(first, os.ErrDeadlineExceeded) {
		t.Fatalf("ask of a stuck daemon: %v, want its deadline", first)
	}
	// The kept error itself, not a second one: nothing was asked.
	_, second := reader.Ask("codex-quota", "/h")
	if second != first { //nolint:errorlint // identity is the claim
		t.Fatalf("second ask of the render: %v, want the first one's %v", second, first)
	}
	reader.stuckAt = reader.stuckAt.Add(-askWait)
	_, later := reader.Ask("git", "/repo")
	if later == first || !errors.Is(later, os.ErrDeadlineExceeded) { //nolint:errorlint // identity is the claim
		t.Fatalf("ask one askWait later: %v, want a new deadline", later)
	}
}

// One reader lives through the daemon's death and its restart: the first ask
// after each says so, and an outage is told once.
func TestReaderSeesTheDaemonDieAndComeBack(t *testing.T) {
	fake := clock.NewFake(epoch)
	server, _ := testServer(t, fake)
	var warn bytes.Buffer
	starts := 0
	reader := &Reader{
		Socket: server.Socket,
		Warn:   &warn,
		Start:  func() error { starts++; return errors.New("no fork") },
	}
	down := func(asks int) {
		t.Helper()
		for range asks {
			if answer, err := reader.Ask("git", "/repo"); err == nil {
				t.Fatalf("ask with no daemon = %+v, want an error", answer)
			}
		}
	}
	serve := func() {
		t.Helper()
		running := server
		running.Daemon = NewDaemon(
			[]Source{(&scripted{fetch: func(context.Context, int) (any, error) { return "main", nil }}).source()},
			fake,
			server.Log,
		)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan int, 1)
		go func() { done <- running.Run(ctx) }()
		// A reader of its own finds the daemon up, so the one under test meets only a live or a dead one.
		probe := &Reader{Socket: server.Socket, Warn: &bytes.Buffer{}, Start: func() error { return nil }}
		testwait.Until(t, "the daemon holding a value", func() (bool, string) {
			answer, err := probe.Ask("git", "/repo")
			return string(answer.Value) == `"main"`, fmt.Sprintf("%s, %v", answer.Value, err)
		})
		if answer, err := reader.Ask("git", "/repo"); err != nil || string(answer.Value) != `"main"` {
			t.Fatalf("first ask of a live daemon = %s, %v; want \"main\"", answer.Value, err)
		}
		cancel()
		testwait.Receive(t, "the daemon leaving", done)
	}
	down(3)
	serve()
	down(2)
	serve()
	line := "statusline: source daemon down: dial unix " + server.Socket + ": connect: no such file or directory\n" +
		"statusline: start source daemon: no fork\n"
	if warn.String() != line+line || starts != 5 {
		t.Fatalf("warned %q, %d starts; want %q and 5", warn.String(), starts, line+line)
	}
}
