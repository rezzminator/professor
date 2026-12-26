package sqlitedb

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/obs"
)

// The openers are the db door's open records (kind, path, dur_ms): a foreign
// open records too, and a store that cannot be created records an ERROR.
func TestOpenersRecordUnderTheDBComponent(t *testing.T) {
	ctx, recorder := obs.Test(t)
	root := t.TempDir()
	path := filepath.Join(root, "own", "pfm.db")
	store, err := OpenStore(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	readOnly, err := OpenReadOnly(path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = readOnly.Close() })
	readWrite, err := OpenReadWrite(path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = readWrite.Close() })
	blocked := filepath.Join(root, "file")
	if err := os.WriteFile(blocked, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(ctx, filepath.Join(blocked, "under-a-file", "pfm.db")); err == nil {
		t.Fatal("a store under a regular file opened")
	}
	records := recorder.Records()
	if len(records) != 4 {
		t.Fatalf("records = %d, want one per open: %s", len(records), recorder.Raw())
	}
	for index, kind := range []string{"store", "readonly", "readwrite", "store"} {
		record := records[index]
		comp, _ := record.Field(obs.FieldComp)
		got, _ := record.Field("kind")
		path, _ := record.Field("path")
		_, timed := record.Field(obs.FieldDur)
		if record.Message != "db.open" || comp != "db" || got != kind || path == nil || path == "" || !timed {
			t.Fatalf("record %d = %s %v, want db.open of comp db, kind %s, with path and dur_ms",
				index, record.Message, record.Fields, kind)
		}
	}
	if records[3].Level != "ERROR" {
		t.Fatalf("the failed open logged at %s, want ERROR", records[3].Level)
	}
}
