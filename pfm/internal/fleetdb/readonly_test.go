package fleetdb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// stageSharedStateVersion creates a current state file, records one kill and
// sets its user_version, so a read-only open meets the given schema.
func stageSharedStateVersion(t *testing.T, path string, version int) {
	t.Helper()
	ctx := context.Background()
	state := openState(t, path)
	must(t, state.Kill(ctx, "kept-kill", 7))
	must(t, state.Close())
	seedSharedState(t, path, fmt.Sprintf("PRAGMA user_version=%d", version))
}

func TestOpenSharedStateReadOnlyNeverCreatesOrMigrates(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		version int // 0: no file
		empty   bool
		seed    string // a file an older pfm left, in place of the staged one
		found   int    // the version a mismatch reports; 0 when the file opens or is absent
	}{
		{name: "absent"},
		{name: "empty", empty: true},
		{name: "older", version: SchemaVersion - 1, found: SchemaVersion - 1},
		{name: "newer", version: SchemaVersion + 1, found: SchemaVersion + 1},
		{name: "current", version: SchemaVersion},
		{name: "retired", version: RetiredSchemaVersion, found: RetiredSchemaVersion},
		{
			name: "older installed file without hidden.revision", version: 3, found: 3,
			seed: v3Schema + "INSERT INTO hidden(uuid,hidden_at) VALUES('kept-kill',7);",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "state", "pfm.db")
			switch {
			case test.empty:
				must(t, os.MkdirAll(filepath.Dir(path), 0o700))
				must(t, os.WriteFile(path, nil, 0o600))
			case test.seed != "":
				must(t, os.MkdirAll(filepath.Dir(path), 0o700))
				seedSharedState(t, path, test.seed)
			case test.version != 0:
				stageSharedStateVersion(t, path, test.version)
			}
			before, _ := os.ReadFile(path)
			state := OpenSharedStateReadOnly(context.Background(), paths.Values{StateDB: path})
			degraded := state.Degraded()
			var mismatch *SchemaMismatchError
			records, err := state.KilledRecords(context.Background())
			switch {
			case test.found != 0:
				if !errors.As(degraded, &mismatch) || mismatch.Found != test.found ||
					mismatch.Newer() != (test.found == SchemaVersion+1) {
					t.Fatalf("degraded=%v, want a mismatch at version %d", degraded, test.found)
				}
				if !errors.As(err, &mismatch) {
					t.Fatalf("mismatched kills=%v err=%v, want the could-not-look error", records, err)
				}
			case test.version == SchemaVersion:
				if degraded != nil || err != nil || records["kept-kill"].KilledAt != 7 {
					t.Fatalf("read-only kills=%v err=%v degraded=%v", records, err, degraded)
				}
			default:
				if !errors.Is(degraded, ErrAbsent) || err != nil || len(records) != 0 {
					t.Fatalf("absent kills=%v err=%v degraded=%v, want none, ErrAbsent", records, err, degraded)
				}
			}
			must(t, state.Close())
			after, _ := os.ReadFile(path)
			if !bytes.Equal(before, after) {
				t.Fatalf("read-only open changed %s", path)
			}
			if test.version == 0 && !test.empty {
				wantNoFile(t, path)
			}
			backups, err := filepath.Glob(path + ".bak-before-v*")
			if err != nil || len(backups) != 0 {
				t.Fatalf("read-only open wrote backups %v (err=%v)", backups, err)
			}
		})
	}
}
