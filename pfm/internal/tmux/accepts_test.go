package tmux

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestAcceptsSeesALiveSocketAndRefusesADeadOne(t *testing.T) {
	directory, err := os.MkdirTemp(paths.TempRoot(), "acc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(directory); err != nil {
			t.Logf("remove %q: %v", directory, err)
		}
	})
	path := filepath.Join(directory, "s")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Accepts(path); err != nil {
		t.Fatalf("a listening socket must accept: %v", err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Accepts(path); err == nil {
		t.Fatal("a socket nobody listens on must be refused")
	}
	if err := Accepts(filepath.Join(directory, "missing")); err == nil {
		t.Fatal("a path with no socket must be refused")
	}
}

// TestNothingListens: only a missing file and a socket that refuses are
// "nothing listens"; every other answer leaves the question to tmux.
func TestNothingListens(t *testing.T) {
	directory, err := os.MkdirTemp(paths.TempRoot(), "nl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(directory); err != nil {
			t.Logf("remove %q: %v", directory, err)
		}
	})
	listen := func(name string) *net.UnixListener {
		listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(directory, name), Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = listener.Close() })
		return listener
	}
	listen("live")
	stale := listen("stale")
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	faked := WithClientRunner(context.Background(), &deps.FakeRunner{})
	for _, tc := range []struct {
		name string
		ctx  context.Context
		path string
		want bool
	}{
		{"missing", context.Background(), "missing", true},
		{"refused", context.Background(), "stale", true},
		{"listening", context.Background(), "live", false},
		{"no socket", context.Background(), "file", false},
		{"past sun_path", context.Background(), strings.Repeat("s", 200), false},
		{"a runner stands in", faked, "stale", false},
	} {
		if got := NothingListens(tc.ctx, filepath.Join(directory, tc.path)); got != tc.want {
			t.Errorf("%s: NothingListens() = %v, want %v", tc.name, got, tc.want)
		}
	}
	if NothingListens(context.Background(), "") {
		t.Error("an empty path: NothingListens() = true, want tmux asked")
	}
}
