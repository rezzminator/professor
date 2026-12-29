//go:build jail

package fleetdb

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// A launch is read back as recorded, a repeat keeps its launch time, and another session misses.
func TestRecordLaunchThenLaunchFor(t *testing.T) {
	t.Parallel()
	_, values := openFileTestStore(t)
	ctx := context.Background()
	launches, err := OpenLaunches(ctx, values)
	must(t, err)
	defer closeAndReport(t, launches)
	first := Launch{SessionID: "S", Engine: pfmengine.ID("cc"), Account: 2, Cache1H: true}
	for _, step := range []struct {
		account int
		cache   bool
		at      int64
	}{{2, true, 100}, {3, false, 200}} {
		record := first
		record.Account, record.Cache1H = step.account, step.cache
		must(t, RecordLaunch(ctx, values, record, step.at))
		record.LaunchedAt, record.UpdatedAt = 100, step.at
		expect(t, "LaunchFor(S)", record)(launches.LaunchFor(ctx, "S"))
	}
	if _, err := launches.LaunchFor(ctx, "unknown"); !errors.Is(err, ErrNoLaunch) {
		t.Fatalf("miss=%v", err)
	}
}

func TestLaunchForV1DoesNotMigrate(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	testjail.DatabaseFiles(t, root)
	values := paths.Values{StateDB: filepath.Join(root, "pfm.db")}
	seedSharedState(t, values.StateDB, schemaDDL)
	l, err := OpenLaunches(context.Background(), values)
	must(t, err)
	defer closeAndReport(t, l)
	if _, err := l.LaunchFor(context.Background(), "S"); !errors.Is(err, ErrNoLaunch) {
		t.Fatalf("v1 miss=%v", err)
	}
	db, err := sql.Open("sqlite", values.StateDB)
	must(t, err)
	wantScalar(t, db, "PRAGMA user_version", 0)
	must(t, db.Close())
	openState(t, values.StateDB)
	if _, err := os.Stat(values.StateDB + ".bak-before-v2"); err != nil {
		t.Fatalf("reader migrated v1: %v", err)
	}
}

func TestLaunchForBrokenFileReturnsError(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	testjail.DatabaseFiles(t, root)
	values := paths.Values{StateDB: filepath.Join(root, "pfm.db")}
	must(t, os.WriteFile(values.StateDB, []byte("not sqlite"), 0o600))
	l, err := OpenLaunches(context.Background(), values)
	must(t, err)
	defer closeAndReport(t, l)
	if _, err := l.LaunchFor(context.Background(), "S"); err == nil || errors.Is(err, ErrNoLaunch) {
		t.Fatalf("broken query=%v", err)
	}
}
