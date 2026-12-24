package deps

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDialUnixReachesAListeningSocketAndNamesAMissingOne(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "s.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	conn, err := DialUnix(context.Background(), path, time.Second)
	if err != nil {
		t.Fatalf("DialUnix(%s): %v", path, err)
	}
	_ = conn.Close()
	if conn, err := DialUnix(context.Background(), filepath.Join(root, "missing.sock"), time.Second); err == nil {
		_ = conn.Close()
		t.Fatal("DialUnix on a missing socket succeeded, want an error")
	}
}

func TestListenUnixOwnerOnlyBindsForItsOwnerAndRestoresTheUmask(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "s.sock")
	listener, err := ListenUnixOwnerOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	after := filepath.Join(root, "after")
	if err := os.WriteFile(after, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]os.FileMode{path: 0o600, after: 0o644} {
		info, err := os.Stat(file)
		if err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: mode %v, err %v; want %v", file, info.Mode().Perm(), err, want)
		}
	}
	if _, err := ListenUnixOwnerOnly(path); err == nil {
		t.Error("a second bind of a bound path succeeded, want an error")
	}
}
