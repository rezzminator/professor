//go:build jail

package fleetdb

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// The schema is a compatibility surface for existing fleet databases, so its
// columns and constraints stay exact.
func TestSharedSchemaIsComplete(t *testing.T) {
	t.Parallel()
	// The file: journal_mode=wal is a property of the file, never of the in-memory state.
	state, _ := openFileTestStore(t)
	ctx := context.Background()

	tables := queryColumn(t, state, `
SELECT name FROM sqlite_master
WHERE type='table' AND name NOT LIKE 'sqlite_%'
ORDER BY name`)
	want := []string{"chat", "chat_space", "children", "comms", "hidden", "launch", "meta", "schedules", "seat"}
	if !reflect.DeepEqual(tables, want) {
		t.Fatalf("shared tables = %v, want %v", tables, want)
	}

	// Kills are uuid-keyed, with no engine column.
	wantColumns(t, state, "hidden", "uuid", "hidden_at", "at_payload", "revision")
	wantColumns(t, state, "children", "kind", "key", "val", "created_at")
	wantColumns(t, state, "meta", "key", "val", "updated_at")
	wantColumns(t, state, "comms",
		"id", "at_ns", "kind", "sender_session", "sender_label", "sender_uuid",
		"target", "receiver_socket", "receiver_pane", "group_name", "members", "message")
	wantColumns(t, state, "launch", "session_id", "engine", "account", "cache1h", "launched_at", "updated_at")
	wantScalar(t, state.db, "PRAGMA user_version", SchemaVersion)
	wantNoFile(t, state.path+".bak-before-v2")
	// Initialization stamps the schema version.
	if version, found, err := state.Meta(ctx, "schema_version"); err != nil || !found || version != "1" {
		t.Fatalf("schema_version = %q, %v, %v", version, found, err)
	}
	wantScalar(t, state.db, "PRAGMA journal_mode", "wal")
	if got := scalar(t, state.db, "PRAGMA busy_timeout"); got == "0" {
		t.Fatal("busy_timeout = 0: a concurrent sqlite3 CLI writer would fail instead of queue")
	}
}

// openFileTestStore opens the shared state file under a fresh temp root, for a test of the file
// itself: its path, a second connection, a reopen, a file beside it.
func openFileTestStore(t *testing.T) (*Store, paths.Values) {
	t.Helper()

	root := t.TempDir()
	testjail.DatabaseFiles(t, root)
	values := paths.Values{
		StateDB: filepath.Join(root, "cc", "pfm.db"),
		Home:    filepath.Join(root, "home"),
	}
	return openState(t, values.StateDB), values
}
