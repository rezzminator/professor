//go:build jail

package gather

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// TestProbeServerNeverReadsAFailureAsDead pins the one liveness answer: only
// tmux's own "no server" words are dead, a server past the bound is
// unresponsive, and every other failure is unknown with tmux's reason.
func TestProbeServerNeverReadsAFailureAsDead(t *testing.T) {
	// A listening socket: the kernel passes it, so the fake tmux's answer decides.
	socket := listeningSocket(t)
	cases := []struct {
		name      string
		script    string
		want      ServerState
		wantPanes []string
		wantErr   string
	}{
		{
			"panes",
			"printf '" + paneLine("%%1", "42", "0") + paneLine("%%2", "42", "1") + "'",
			ServerAlive,
			[]string{"%1", "%2"},
			"",
		},
		{
			// tmux 3.8 prints no pane_pid once a dead pane's descriptor closes.
			"exited",
			"printf '" + paneLine("%%3", "", "1") + "'",
			ServerAlive,
			[]string{"%3"},
			"",
		},
		{"unreadable", "printf 'garbage\\n'", ServerUnknown, nil, "returned 1 pane fields"},
		{"empty", "echo 'no current target' >&2; exit 1", ServerAlive, nil, ""},
		{"dead", "echo 'no server running on /tmp/x' >&2; exit 1", ServerDead, nil, ""},
		{"refused", "echo 'error connecting to /tmp/x (Connection refused)' >&2; exit 1", ServerDead, nil, ""},
		// The client connected, then its server ended before answering: tmux
		// 3.4 raced against kill-server said this 238 times in 300, and every
		// next probe said "no server running".
		{"lost", "echo 'server exited unexpectedly' >&2; exit 1", ServerDead, nil, ""},
		{"denied", "echo 'connect failed: permission denied' >&2; exit 1", ServerUnknown, nil, "permission denied"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			binary := filepath.Join(t.TempDir(), "tmux")
			if err := testjail.WriteExecutable(binary, []byte("#!/bin/sh\n"+tc.script+"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			state, panes, err := ProbeServer(context.Background(), binary, socket)
			var ids []string
			for _, pane := range panes {
				ids = append(ids, pane.PaneID)
			}
			if state != tc.want || !slices.Equal(ids, tc.wantPanes) {
				t.Fatalf("ProbeServer() = %v %q %v, want %v %q", state, ids, err, tc.want, tc.wantPanes)
			}
			if tc.name == "panes" {
				pane := panes[1]
				if !pane.Dead || pane.PID != 42 || pane.TTY != "/dev/pts/7" || pane.CurrentCommand != "claude" ||
					pane.WindowIndex != 3 || pane.SessionName != "cc-1" || pane.Socket != "x" || panes[0].Dead {
					t.Fatalf("ProbeServer() panes = %+v, want every paneFormat field read", panes)
				}
			}
			if tc.name == "exited" && (!panes[0].Dead || panes[0].PID != 0) {
				t.Fatalf("ProbeServer() exited pane = %+v, want dead with PID 0", panes[0])
			}
			if tc.wantErr == "" && err != nil ||
				tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("ProbeServer() error = %v, want %q", err, tc.wantErr)
			}
		})
	}
	t.Run("kernel first", probeDoorsAskTheKernelFirst)
	t.Run("hung", func(t *testing.T) {
		// exec, so the killed client is the process holding its pipes: the
		// probe returns at its bound, not after the door's pipe wait.
		binary := filepath.Join(t.TempDir(), "tmux")
		if err := testjail.WriteExecutable(binary, []byte("#!/bin/sh\n"+testwait.Hold+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		fake := clock.NewFake(time.Unix(0, 0))
		var state ServerState
		err := endAtProbeBound(t, fake, 1, func() error {
			var err error
			state, _, err = ProbeServer(WithProbeClock(context.Background(), fake), binary, socket)
			return err
		})
		want := "tmux server did not answer within 2s: " + socket
		if state != ServerUnresponsive || !errors.Is(err, ErrServerUnresponsive) || err.Error() != want {
			t.Fatalf("ProbeServer() over a hung server = %v %v, want unresponsive %q", state, err, want)
		}
	})
	t.Run("production bound", func(t *testing.T) {
		err := Unresponsive(context.Background(), testwait.Expired(), "/tmp/x")
		if want := "tmux server did not answer within 2s: /tmp/x"; err == nil || err.Error() != want {
			t.Fatalf("Unresponsive() under a context carrying no bound = %v, want %q", err, want)
		}
	})
}

// paneLine is one paneFormat answer line, printf-escaped: session cc-1
// on /dev/pts/7 running claude in window 3.
func paneLine(paneID, pid, dead string) string {
	fields := []string{"cc-1", "@1", "win", "title", "/dev/pts/7", pid, paneID, "1", "/work", "claude", dead, "3"}
	return strings.Join(fields, "\\037") + "\\n"
}

// TestTmuxReadGivesUpOnAFrozenServer pins TmuxRead's bound: a chat server that
// accepts its socket and never answers (stopped or wedged) fails the read
// within ProbeTimeout, as the fleet scan's own probe does, so one frozen server
// never hangs `pfm chat ls` or the MCP ls.
func TestTmuxReadGivesUpOnAFrozenServer(t *testing.T) {
	testjail.TmuxServer(t)
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	socketPath := filepath.Join(testjail.ShortRoot(t), "cc-1")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	held := make(chan net.Conn, 16)
	t.Cleanup(func() {
		_ = listener.Close()
		for len(held) > 0 {
			_ = (<-held).Close()
		}
	})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			held <- conn // held open, never answered
		}
	}()
	fake := clock.NewFake(time.Unix(0, 0))
	err = endAtProbeBound(t, fake, 1, func() error {
		_, err := TmuxRead(WithProbeClock(context.Background(), fake), socketPath,
			"show-options", "-qv", "-t", "cc-1", "@pfm_herdr")
		return err
	})
	if err == nil || !strings.Contains(err.Error(), ProbeTimeout.String()) {
		t.Fatalf("read of a frozen server = %v, want an error naming the %s bound", err, ProbeTimeout)
	}
}

// listeningSocket is a unix socket named x that something listens on.
func listeningSocket(t *testing.T) string {
	t.Helper()
	path := filepath.Join(testjail.ShortRoot(t), "x")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return path
}

// probeDoorsAskTheKernelFirst: a socket the kernel refuses, and a missing one,
// read as gone through every probe door with no tmux process started; a
// listening one is read by tmux as before.
func probeDoorsAskTheKernelFirst(t *testing.T) {
	t.Helper()
	root := testjail.ShortRoot(t)
	ran := filepath.Join(root, "tmux-ran")
	binary := filepath.Join(root, "tmux")
	script := "#!/bin/sh\necho ran >>" + ran + "\necho 'no current target' >&2\nexit 1\n"
	if err := testjail.WriteExecutable(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	refused := filepath.Join(root, "cc-1")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: refused, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for name, socket := range map[string]string{"refused": refused, "missing": filepath.Join(root, "cc-9")} {
		t.Run(name, func(t *testing.T) {
			state, panes, err := ProbeServer(ctx, binary, socket)
			if state != ServerDead || panes != nil || err != nil {
				t.Errorf("ProbeServer() = %v %v %v, want dead", state, panes, err)
			}
			want := "no tmux server on socket: " + socket
			if _, err := ProbePanes(ctx, binary, socket); !errors.Is(err, ErrServerGone) || err.Error() != want {
				t.Errorf("ProbePanes() = %v, want %q", err, want)
			}
			client := TmuxProbe{Binary: binary, TmuxDir: root}
			want = "no tmux server on socket: " + filepath.Base(socket)
			_, err = client.ListPanes(ctx, filepath.Base(socket))
			if !errors.Is(err, ErrServerGone) || err.Error() != want {
				t.Errorf("ListPanes() = %v, want %q", err, want)
			}
			want = "read tmux option " + filepath.Base(socket) + " set-titles: no tmux server on socket"
			_, err = client.ShowGlobalOption(ctx, filepath.Base(socket), "set-titles")
			if !errors.Is(err, ErrServerGone) || err.Error() != want {
				t.Errorf("ShowGlobalOption() = %v, want %q", err, want)
			}
			want = "read tmux options of " + filepath.Base(socket) + ": no tmux server on socket"
			_, err = client.ShowGlobalOptions(ctx, filepath.Base(socket), []string{"set-titles"})
			if !errors.Is(err, ErrServerGone) || err.Error() != want {
				t.Errorf("ShowGlobalOptions() = %v, want %q", err, want)
			}
		})
	}
	// TmuxRead runs the registered tmux, so its proof is the error alone: the
	// test process refuses a real tmux, which would read as "could not run".
	_, err = TmuxRead(ctx, refused, "show-options", "-qv")
	want := "tmux show-options -qv: no tmux server on socket: " + refused
	if !errors.Is(err, ErrServerGone) || err.Error() != want {
		t.Errorf("TmuxRead() = %v, want %q", err, want)
	}
	snapshot, err := ProbeTmuxReadOnly(ctx, root, TmuxProbe{Binary: binary, TmuxDir: root}, time.Unix(0, 0))
	warned := len(snapshot.ProbeWarnings) + len(snapshot.Unreadable) + len(snapshot.EmptyServers)
	if err != nil || warned != 0 {
		t.Errorf("ProbeTmuxReadOnly() = %+v %v, want a silent dead socket", snapshot, err)
	}
	if _, err := os.Stat(ran); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a tmux process ran for a socket nothing listens on (stat %s: %v)", ran, err)
	}
	live := listeningSocket(t)
	if state, _, err := ProbeServer(ctx, binary, live); state != ServerAlive || err != nil {
		t.Errorf("ProbeServer() over a listening socket = %v %v, want alive", state, err)
	}
	if _, err := os.Stat(ran); err != nil {
		t.Errorf("the listening socket's server was not asked: %v", err)
	}
}
