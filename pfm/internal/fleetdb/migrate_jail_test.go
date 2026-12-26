//go:build jail

package fleetdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func TestSharedMigrationFromV1PreservesRowsAndBacksUp(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	testjail.DatabaseFiles(t, root)
	path := filepath.Join(root, "pfm.db")
	ctx := context.Background()
	db, err := sql.Open("sqlite", path)
	must(t, err)
	var mode string
	if err := db.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode=%q,%v", mode, err)
	}
	if _, err := db.ExecContext(
		ctx,
		schemaDDL+`CREATE TABLE swap_event(id INTEGER PRIMARY KEY, detail TEXT); INSERT INTO swap_event(detail) VALUES('old'); INSERT INTO hidden(uuid,hidden_at) VALUES('keep',77);`,
	); err != nil {
		t.Fatal(err)
	}
	defer closeAndReport(t, db)
	state := openState(t, path)
	wantScalar(t, state.db, "PRAGMA user_version", SchemaVersion)
	wantScalar(t, state.db, "SELECT count(*) FROM sqlite_master WHERE name='swap_event'", 0)
	wantScalar(t, state.db, "SELECT count(*) FROM launch", 0)
	wantScalar(t, state.db, "SELECT hidden_at FROM hidden WHERE uuid='keep'", 77)
	backup, err := sql.Open("sqlite", path+".bak-before-v2")
	must(t, err)
	defer closeAndReport(t, backup)
	wantScalar(t, backup, "SELECT count(*) FROM swap_event", 1)
}

// A writable open drops the retired issues ledger with no schema bump, copying
// the file aside first when the table holds rows.
func TestSharedOpenDropsTheRetiredIssuesTable(t *testing.T) {
	t.Parallel()
	for _, rows := range []int{2, 0} {
		t.Run(fmt.Sprintf("rows=%d", rows), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			testjail.DatabaseFiles(t, dir)
			path := filepath.Join(dir, "pfm.db")
			seedSharedState(t, path, retiredIssuesSeed(rows))
			state := openState(t, path)
			wantScalar(t, state.db, "PRAGMA user_version", SchemaVersion) // the drop needs no bump
			wantScalar(t, state.db, countIssueObjects, 0)
			wantScalar(t, state.db, "SELECT hidden_at FROM hidden WHERE uuid='keep'", 77)
			backupPath := path + ".bak-before-issues-drop"
			if rows == 0 {
				wantNoFile(t, backupPath)
				return
			}
			backup, err := sql.Open("sqlite", backupPath)
			must(t, err)
			defer closeAndReport(t, backup)
			wantScalar(t, backup, "SELECT count(*) FROM issues", rows)
		})
	}
}

func TestSharedMigrationBackupFailureLeavesV1(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	testjail.DatabaseFiles(t, root)
	path := filepath.Join(root, "pfm.db")
	seedSharedState(t, path, schemaDDL)
	must(t, os.Mkdir(path+".bak-before-v2", 0o700))
	state := OpenSharedState(context.Background(), paths.Values{StateDB: path})
	if err := state.Degraded(); err == nil || !strings.Contains(err.Error(), "backup") {
		t.Fatalf("Degraded()=%v, want backup failure", err)
	}
	_ = state.Close()
	db, err := sql.Open("sqlite", path)
	must(t, err)
	defer closeAndReport(t, db)
	wantScalar(t, db, "PRAGMA user_version", 0)
}

func TestSharedMigrationReopenKeepsBackup(t *testing.T) {
	t.Parallel()
	state, values := openFileTestStore(t)
	must(t, state.Close())
	openState(t, values.StateDB)
	wantNoFile(t, values.StateDB+".bak-before-v2")
}

func TestSharedMigrationRejectsNewerVersion(t *testing.T) {
	t.Parallel()
	state, values := openFileTestStore(t)
	newer := SchemaVersion + 1
	run(t, state, fmt.Sprintf("PRAGMA user_version=%d", newer))
	must(t, state.Close())
	second := OpenSharedState(context.Background(), values)
	if got, want := strings.NewReplacer(values.StateDB, "{db}", strconv.Itoa(newer), "{newer}", strconv.Itoa(SchemaVersion),
		"{version}").
		Replace(fmt.Sprint(second.Degraded())),
		"migrate shared state database: shared database {db} schema version {newer} is newer than binary version {version}"; got != want {
		t.Fatalf("Degraded() = %q, want %q", got, want)
	}
	_ = second.Close()
}

func TestSharedMigrationRenamesStoredCalls(t *testing.T) {
	t.Parallel()
	for _, version := range []int{3, 4, 5} {
		t.Run(strconv.Itoa(version), func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			testjail.DatabaseFiles(t, dir)
			path := filepath.Join(dir, "pfm.db")
			seed := v3Schema + fmt.Sprintf("PRAGMA user_version=%d;", version) + `
INSERT INTO comms(id,at_ns,kind,sender_session,sender_label,sender_uuid,target,receiver_socket,receiver_pane,group_name,members,message)
VALUES(7,100,'inject','sender','Sender','uuid','target','socket','%1','group','members','full body');
INSERT INTO comms(id,at_ns,kind,message) VALUES(8,101,'group','group body'),(9,102,'spawn','spawn body');`
			wantBackupVersion, wantOriginalKind := 5, "inject"
			if version == 5 {
				seed += migrationV5 + "\nPRAGMA user_version=5;"
				wantBackupVersion, wantOriginalKind = 6, KindCall
			}
			seedSharedState(t, path, seed)
			state := openState(t, path)
			rows, err := state.CommsSince(ctx, 0, 10)
			want := CommsEvent{
				ID: 7, AtNS: 100, Kind: KindCall, SenderSession: "sender", SenderLabel: "Sender", SenderUUID: "uuid",
				Target: "target", ReceiverSocket: "socket", ReceiverPane: "%1", GroupName: "group",
				Members: "members", Message: "full body",
			}
			if err != nil || len(rows) != 3 || rows[2] != want || rows[1].Kind != "group" || rows[0].Kind != KindSpawn {
				t.Fatalf("migrated comms=%+v,%v want old row%+v", rows, err, want)
			}
			must(t, state.RecordComms(ctx, CommsEvent{AtNS: 103, Kind: KindCall, Message: "new call"}))
			rows, err = state.CommsSince(ctx, 103, 1)
			if err != nil || len(rows) != 1 || rows[0].Kind != KindCall || rows[0].Message != "new call" {
				t.Fatalf("new stored call=%+v,%v", rows, err)
			}
			wantScalar(t, state.db, "PRAGMA user_version", SchemaVersion)
			// The backup marks the first pending migration, not the latest schema version.
			backup, err := sqlitedb.OpenReadOnly(path+".bak-before-v"+strconv.Itoa(wantBackupVersion), time.Second)
			if err != nil {
				t.Fatalf("open backup before migration %d: %v", wantBackupVersion, err)
			}
			defer closeAndReport(t, backup)
			wantScalar(t, backup, "SELECT kind FROM comms WHERE id=7", wantOriginalKind)
		})
	}
}

// A reader's snapshot holds the WAL briefly while another opener reads the
// schema version; the backup waits it out instead of failing the open.
func TestBackupBeforeMigrationWaitsOutBusyCheckpoint(t *testing.T) {
	db, path, release := heldBackupSnapshot(t)
	fake := processClock(t)
	done := make(chan error, 1)
	go func() { done <- BackupBeforeMigration(context.Background(), db, path, 7, true) }()
	// The reader lets go only once the backup is provably retrying the busy checkpoint.
	testwait.Until(t, "the backup to retry the busy WAL checkpoint", func() (bool, string) {
		return testwait.Blocked("clock.(*Fake).Sleep", "fleetdb.checkpointBeforeBackup")
	})
	must(t, release())
	var backupErr error
	testwait.Until(t, "the backup to finish after the reader let go", func() (bool, string) {
		select {
		case backupErr = <-done:
			return true, ""
		default:
		}
		if blocked, _ := testwait.Blocked("clock.(*Fake).Sleep", "fleetdb.checkpointBeforeBackup"); blocked {
			fake.Advance(10 * time.Millisecond)
		}
		return false, fake.String()
	})
	if backupErr != nil {
		t.Fatalf("backup with a briefly held reader: %v", backupErr)
	}
	backup, err := sql.Open("sqlite", path+".bak-before-v7")
	must(t, err)
	defer closeAndReport(t, backup)
	wantScalar(t, backup, "SELECT count(*) FROM t", 2)
}

func TestBackupBeforeMigrationBoundsBusyCheckpoint(t *testing.T) {
	for _, test := range []struct {
		name    string
		wait    time.Duration
		advance time.Duration // how far the fake clock moves once the checkpoint retries
		want    string
	}{
		{name: "retry budget", wait: 6 * time.Second, advance: 5 * time.Second, want: "WAL checkpoint busy after"},
		{
			name: "caller deadline", wait: 50 * time.Millisecond, advance: 50 * time.Millisecond,
			want: "wait for busy WAL checkpoint",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			db, path, _ := heldBackupSnapshot(t)
			// A checkpoint must not wait the store's ten seconds on every attempt.
			_, err := db.Exec("PRAGMA busy_timeout=10000")
			must(t, err)
			fake := processClock(t)
			ctx, cancel := clock.WithTimeout(context.Background(), fake, test.wait)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- BackupBeforeMigration(ctx, db, path, 7, true) }()
			testwait.Until(t, "the backup to retry the busy WAL checkpoint", func() (bool, string) {
				return testwait.Blocked("clock.(*Fake).Sleep", "fleetdb.checkpointBeforeBackup")
			})
			fake.Advance(test.advance)
			err, _ = testwait.Receive(t, "the bounded backup to give up", done)
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("backup error=%v, want deadline with %q", err, test.want)
			}
			if test.name == "retry budget" && ctx.Err() != nil {
				t.Fatal("checkpoint exhausted the caller's deadline instead of its own retry budget")
			}
			wantScalar(t, db, "PRAGMA busy_timeout", 10000)
			wantNoFile(t, path+".bak-before-v7")
		})
	}
}

// heldBackupSnapshot keeps frames newer than a second connection's snapshot in
// the WAL. Cleanup releases the reader even when the assertion fails.
func heldBackupSnapshot(t *testing.T) (*sql.DB, string, func() error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pfm.db")
	ctx := context.Background()
	db, err := sql.Open("sqlite", path)
	must(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { closeAndReport(t, db) })
	var mode string
	if err := db.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode=%q,%v", mode, err)
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE t(v INTEGER); INSERT INTO t VALUES(1)"); err != nil {
		t.Fatal(err)
	}
	other, err := sql.Open("sqlite", path)
	must(t, err)
	t.Cleanup(func() { closeAndReport(t, other) })
	reader, err := other.Conn(ctx)
	must(t, err)
	var once sync.Once
	var releaseErr error
	release := func() error {
		once.Do(func() {
			_, err := reader.ExecContext(ctx, "ROLLBACK")
			releaseErr = errors.Join(err, reader.Close())
		})
		return releaseErr
	}
	t.Cleanup(func() {
		if err := release(); err != nil {
			t.Error(err)
		}
	})
	if _, err := reader.ExecContext(ctx, "BEGIN"); err != nil {
		t.Fatal(err)
	}
	var count int
	must(t, reader.QueryRowContext(ctx, "SELECT count(*) FROM t").Scan(&count))
	if _, err := db.ExecContext(ctx, "INSERT INTO t VALUES(2)"); err != nil {
		t.Fatal(err)
	}
	return db, path, release
}
