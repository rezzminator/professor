package schedule

import (
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// One holder at a time takes the schedule lock, and a release hands it on.
func TestTakeFireLockHasOneHolder(t *testing.T) {
	values := paths.Values{StateDB: filepath.Join(t.TempDir(), "state", "pfm.db")}
	unlock, held, err := TakeFireLock(values)
	if err != nil || !held {
		t.Fatalf("first take = %v, %v; want held", held, err)
	}
	if _, held, err := TakeFireLock(values); err != nil || held {
		t.Fatalf("second take = %v, %v; want another holder", held, err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	unlock, held, err = TakeFireLock(values)
	if err != nil || !held {
		t.Fatalf("take after release = %v, %v; want held", held, err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
}
