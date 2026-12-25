package source

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/filelock"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

func TestManagedNeedsTheInstalledServiceAndItsManager(t *testing.T) {
	const unit, plist, manager = "home/.config/systemd/user/pfm-statusline.service",
		"home/Library/LaunchAgents/com.professor.pfm.statusline.plist", "run/systemd/private"
	for _, tc := range []struct {
		name  string
		kind  servicemanager.Kind
		files []string
		want  bool
	}{
		{"systemd unit and manager", servicemanager.KindSystemd, []string{unit, manager}, true},
		{"systemd unit without a user manager", servicemanager.KindSystemd, []string{unit}, false},
		{"user manager without the unit", servicemanager.KindSystemd, []string{manager}, false},
		{"launchd agent", servicemanager.KindLaunchd, []string{plist}, true},
		{"launchd without the agent", servicemanager.KindLaunchd, []string{unit, manager}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, file := range tc.files {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(root, file)), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, file), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := Managed(tc.kind, filepath.Join(root, "home"), filepath.Join(root, "run")); got != tc.want {
				t.Fatalf("Managed = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestStarterStartsOneDaemonAGap(t *testing.T) {
	fake := clock.NewFake(epoch)
	managed, spawns := false, 0
	var spawnErr error
	socket := filepath.Join(t.TempDir(), "state", "s.sock")
	starter := Starter{
		Socket: socket, Managed: func() bool { return managed }, Clock: fake,
		Spawn: func() error { spawns++; return spawnErr },
	}
	step := func(name string, wantSpawns int, wantErr error) {
		t.Helper()
		if err := starter.Start(); !errors.Is(err, wantErr) || spawns != wantSpawns {
			t.Fatalf("%s: err %v, %d spawns; want %v and %d", name, err, spawns, wantErr, wantSpawns)
		}
	}
	managed = true
	step("a service manages it", 0, nil)
	managed = false
	step("first start", 1, nil)
	fake.Advance(startGap - time.Nanosecond)
	step("inside the gap", 1, nil)
	fake.Advance(time.Nanosecond)
	spawnErr = errors.New("no fork")
	step("a gap later", 2, spawnErr)
	step("at once after a failed spawn", 2, nil)
	fake.Advance(time.Second - time.Nanosecond)
	step("under a second after it", 2, nil)
	fake.Advance(time.Nanosecond)
	spawnErr = nil
	step("a second after a failed spawn", 3, nil)
	fake.Advance(startGap - time.Nanosecond)
	step("a started daemon holds the whole gap again", 3, nil)
	fake.Advance(startGap)
	lock, held, err := filelock.Take("start lock", socket+".start")
	if err != nil || !held {
		t.Fatalf("hold the start lock: %t, %v", held, err)
	}
	step("another process is starting one", 3, nil)
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(socket+".start", []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	step("an unreadable stamp is no start", 4, nil)
}
