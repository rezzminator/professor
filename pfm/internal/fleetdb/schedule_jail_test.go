//go:build jail

package fleetdb

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestSharedMigrationFromV2AddsSchedulesAndBacksUp(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	testjail.DatabaseFiles(t, root)
	path := filepath.Join(root, "pfm.db")
	seedSharedState(t, path, "PRAGMA journal_mode=WAL;"+schemaDDL+migrationV2+
		"INSERT INTO launch VALUES('keep','claude',1,0,5,5); PRAGMA user_version=2;")
	state := openState(t, path)
	wantScalar(t, state.db, "PRAGMA user_version", SchemaVersion)
	wantScalar(t, state.db, "SELECT count(*) FROM launch WHERE session_id='keep'", 1)
	_, err := state.CreateSchedule(context.Background(), newTestSchedule("s", time.Unix(1, 0), time.Hour))
	must(t, err)
	_, err = os.Stat(path + ".bak-before-v3")
	must(t, err)
}
