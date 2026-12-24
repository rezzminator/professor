package source

import (
	"path/filepath"
	"testing"
)

func TestTakeLockIsHeldByOneUntilItCloses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	first, held, err := TakeLock("test lock", path)
	if err != nil || !held {
		t.Fatalf("first take: held %t, err %v", held, err)
	}
	if second, held, err := TakeLock("test lock", path); second != nil || held || err != nil {
		t.Fatalf("second take while held = %v, %t, %v; want nil, false, nil", second, held, err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	third, held, err := TakeLock("test lock", path)
	if err != nil || !held {
		t.Fatalf("take after the release: held %t, err %v", held, err)
	}
	if err := third.Close(); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "absent", "x.lock")
	if _, _, err := TakeLock("test lock", missing); err == nil ||
		err.Error() != "open test lock "+missing+": open "+missing+": no such file or directory" {
		t.Fatalf("take in an absent directory: err %v", err)
	}
}
