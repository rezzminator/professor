package deps

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestProbeUnixAnswersAsDialUnix holds the one-connect probe to the dialer's own words on every file kind.
func TestProbeUnixAnswersAsDialUnix(t *testing.T) {
	root := t.TempDir()
	live, dead := filepath.Join(root, "live"), filepath.Join(root, "dead")
	for _, path := range []string{live, dead} {
		listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		listener.SetUnlinkOnClose(false)
		if path == live {
			t.Cleanup(func() { _ = listener.Close() })
		} else if err := listener.Close(); err != nil {
			t.Fatal(err)
		}
	}
	plain := filepath.Join(root, "plain")
	if err := os.WriteFile(plain, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		path  string
		fails bool
	}{
		{live, false},
		{dead, true},
		{plain, true},
		{filepath.Join(root, "missing"), true},
		{filepath.Join(root, strings.Repeat("long", 40)), true},
	} {
		want := ""
		if connection, err := DialUnix(context.Background(), test.path, time.Second); err != nil {
			want = err.Error()
		} else {
			_ = connection.Close()
		}
		got := ""
		if err := ProbeUnix(context.Background(), test.path, time.Second); err != nil {
			got = err.Error()
		}
		if got != want || (got != "") != test.fails {
			t.Errorf("ProbeUnix(%s) = %q, DialUnix %q, want a failure %t", test.path, got, want, test.fails)
		}
	}
}

func BenchmarkUnixProbeOfADeadSocket(b *testing.B) {
	path := filepath.Join(b.TempDir(), "dead")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		b.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	_ = listener.Close()
	b.Run("probe", func(b *testing.B) {
		for b.Loop() {
			_ = ProbeUnix(context.Background(), path, time.Second)
		}
	})
	b.Run("dial", func(b *testing.B) {
		for b.Loop() {
			_, _ = DialUnix(context.Background(), path, time.Second)
		}
	})
}
