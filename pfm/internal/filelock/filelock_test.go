package filelock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/testwait"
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

func TestFileFormsWaitAndGiveUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	open := func() *os.File {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = file.Close() })
		return file
	}
	holder, waiter := open(), open()
	if err := ShareLock(holder); err != nil {
		t.Fatal(err)
	}
	if err := ShareLock(waiter); err != nil {
		t.Fatalf("a second shared lock: %v", err)
	}
	if err := Unlock(waiter); err != nil {
		t.Fatal(err)
	}
	if err := Try(waiter); !errors.Is(err, ErrHeld) {
		t.Fatalf("exclusive beside a shared holder = %v, want ErrHeld", err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	fake := clock.NewFake(time.Unix(0, 0))
	if lockErr, waitErr := LockPolling(ended, fake, waiter, time.Second); lockErr != nil ||
		!errors.Is(waitErr, context.Canceled) {
		t.Fatalf("poll past an ended context = %v, %v", lockErr, waitErr)
	}
	if err := LockWithin(fake, waiter, 0, time.Second); err != ErrHeld {
		t.Fatalf("within no time = %v, want the bare ErrHeld", err)
	}
	testwait.ExactBounds(t)
	testwait.ProcessClock(t, fake)
	awaited := make(chan error, 1)
	go func() { awaited <- Await(waiter) }()
	testwait.Until(t, "await to wait on the held lock", func() (bool, string) {
		return testwait.Blocked("filelock.LockWithin", "filelock.Await")
	})
	fake.Advance(30 * time.Second)
	err, _ := testwait.Receive(t, "the await to give up", awaited)
	if err == nil || err.Error() != "still held after 30s: resource temporarily unavailable" ||
		!errors.Is(err, ErrHeld) {
		t.Fatalf("await of a held lock = %v", err)
	}
	if err := Unlock(holder); err != nil {
		t.Fatal(err)
	}
	if err := Await(waiter); err != nil {
		t.Fatalf("await of a free lock: %v", err)
	}
}
