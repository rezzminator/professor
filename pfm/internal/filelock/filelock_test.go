package filelock

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

func TestTakeIsHeldByOneUntilItCloses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	first, held, err := Take("test lock", path)
	if err != nil || !held {
		t.Fatalf("first take: held %t, err %v", held, err)
	}
	if second, held, err := Take("test lock", path); second != nil || held || err != nil {
		t.Fatalf("second take while held = %v, %t, %v; want nil, false, nil", second, held, err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	third, held, err := Take("test lock", path)
	if err != nil || !held {
		t.Fatalf("take after the release: held %t, err %v", held, err)
	}
	if err := third.Close(); err != nil {
		t.Fatal(err)
	}
	fake := clock.NewFake(time.Unix(0, 0))
	waited, err := Wait("test lock", path, fake, 0)
	if err != nil {
		t.Fatalf("wait for a free lock: %v", err)
	}
	if second, err := Wait("test lock", path, fake, 0); second != nil || err == nil ||
		err.Error() != "lock test lock "+path+": still held after 0s" {
		t.Fatalf("wait out a held lock = %v, %v", second, err)
	}
	for _, change := range []struct {
		name string
		make func() error
		want bool
	}{
		{name: "as taken", make: func() error { return nil }, want: true},
		{name: "removed", make: func() error { return os.Remove(path) }},
		{name: "made anew", make: func() error { return os.WriteFile(path, nil, 0o600) }},
	} {
		if err := change.make(); err != nil {
			t.Fatal(err)
		}
		if named, err := stillNamed(waited, path); err != nil || named != change.want {
			t.Fatalf("%s: stillNamed = %t, %v, want %t", change.name, named, err, change.want)
		}
	}
	if err := waited.Close(); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "absent", "x.lock")
	if _, _, err := Take("test lock", missing); err == nil ||
		err.Error() != "open test lock "+missing+": open "+missing+": no such file or directory" {
		t.Fatalf("take in an absent directory: err %v", err)
	}
}
