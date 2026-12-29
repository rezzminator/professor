package fleetdb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// openUnderHeldLock runs open under a deadline bound on fake, the process
// clock, while another holder keeps the migration lock. An open that finishes
// without waiting returns as it is; one that waits on the lock is proven
// waiting (parked in LockMigration's pause) before fake fires its deadline, so the
// wait ends at the deadline and never races it.
func openUnderHeldLock(
	t *testing.T, fake *clock.Fake, bound time.Duration, open func(context.Context) error,
) error {
	t.Helper()
	waiting, cancel := clock.WithTimeout(context.Background(), fake, bound)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- open(waiting) }()
	var openErr error
	finished := false
	testwait.Until(t, "the open to finish or wait on the held migration lock", func() (bool, string) {
		select {
		case openErr = <-done:
			finished = true
			return true, ""
		default:
		}
		return testwait.Blocked("clock.(*Fake).Sleep", "filelock.LockPolling", "fleetdb.LockMigration")
	})
	if finished {
		return openErr
	}
	fake.Advance(bound)
	openErr, _ = testwait.Receive(t, "the open waiting on the held migration lock to end at its deadline", done)
	return openErr
}

// v3Schema is the schema a version-3 pfm leaves: hidden has no revision.
var v3Schema = strings.Replace(
	schemaDDL,
	"'call'",
	"'inject'",
	1,
) + migrationV2 + migrationV3 + "PRAGMA user_version=3;"

func TestSharedOpenUpgradesSupportedSchemasAndPreservesKills(t *testing.T) {
	processClock(t)
	for _, version := range []int{0, 1, 3, 4} {
		t.Run(strconv.Itoa(version), func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "pfm.db")
			if version != 0 {
				seed := schemaDDL
				if version >= 3 {
					seed = v3Schema
				}
				seedSharedState(
					t,
					path,
					seed+fmt.Sprintf(
						"INSERT INTO hidden(uuid,hidden_at) VALUES('kept',77); PRAGMA user_version=%d;",
						version,
					),
				)
			}
			state := openState(t, path)
			revision, err := state.KillWithRevision(ctx, "new", 90)
			if err != nil || revision == "" {
				t.Fatalf("current kill=%q,%v", revision, err)
			}
			wantScalar(t, state.db, "PRAGMA user_version", SchemaVersion)
			must(t, state.Close())
			again := openState(t, path)
			want := map[string]int64{"new": 90}
			if version != 0 {
				want["kept"] = 77
			}
			expect(t, "preserved kills", want)(again.KilledAt(ctx))
		})
	}
}

// seedSeats writes rows past PutSeat, so a moved tmux row stands beside its Herdr seat.
func seedSeats(t *testing.T, path string, seats ...Seat) {
	t.Helper()
	seed := OpenSharedState(context.Background(), paths.Values{StateDB: path})
	for index := range seats {
		values := seatValues(seats[index])
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(values)), ",")
		run(t, seed, "INSERT INTO seat ("+seatColumns+") VALUES ("+placeholders+")", values...)
	}
	must(t, seed.Close())
}

func movedSeat(id, session, backend string, at int64) Seat {
	seat := Seat{SeatID: id, SessionID: session, Backend: backend, State: "live", UpdatedAt: at}
	if backend == "herdr" {
		seat.HerdrSocket, seat.HerdrPane = "/h.sock", id
	}
	return seat
}

func TestSharedOpenRepairsMovedTmuxSeatsWithoutSchemaBump(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pfm.db")
	values := paths.Values{StateDB: path}
	lost := movedSeat("herdr-s3", "S3", "herdr", 200)
	lost.State = "lost"
	seedSeats(t, path,
		movedSeat("tmux-s1", "S1", "tmux", 100), movedSeat("herdr-s1", "S1", "herdr", 200),
		movedSeat("tmux-s2", "S2", "tmux", 300), movedSeat("herdr-s2", "S2", "herdr", 200),
		movedSeat("tmux-s3", "S3", "tmux", 100), lost,
		movedSeat("tmux-empty", "", "tmux", 0),
	)
	state := openState(t, path)
	for id, want := range map[string]bool{"tmux-s1": false, "tmux-s2": true, "tmux-s3": true, "tmux-empty": true} {
		if _, found, err := state.Seat(ctx, id); err != nil || found != want {
			t.Errorf("seat %s found=%v err=%v, want found=%v", id, found, err, want)
		}
	}
	wantScalar(t, state.db, "PRAGMA user_version", SchemaVersion)
	must(t, state.Close())
	release, err := LockMigration(ctx, path)
	must(t, err)
	fake := processClock(t)
	openedErr := openUnderHeldLock(t, fake, time.Second, func(waiting context.Context) error {
		again := OpenSharedState(waiting, values)
		return errors.Join(again.Degraded(), again.Close())
	})
	if err := errors.Join(openedErr, release()); err != nil {
		t.Fatalf("second clean open took migration lock: %v", err)
	}
	state = openState(t, path)
	putSeats(t, state, movedSeat("tmux-s1", "S1", "tmux", 300))
	run(t, state, "UPDATE seat SET updated_at=100 WHERE seat_id='tmux-s1'")
	must(t, state.Close())
	wantNoFile(t, path+".migrate.lock")

	readonly := OpenSharedStateReadOnly(ctx, values)
	defer func() { _ = readonly.Close() }()
	must(t, readonly.Degraded())
	if _, found, err := readonly.Seat(ctx, "tmux-s1"); err != nil || !found {
		t.Fatalf("read-only open repaired stale tmux row: found=%v err=%v", found, err)
	}
}

// A moved-seat repair that cannot run keeps the stale row and the store open:
// it warns and repairs at the next open. Serial: obs.Test.
func TestSharedOpenKeepsMovedTmuxSeatsWhenTheirRepairFails(t *testing.T) {
	ctx, recorder := obs.Test(t)
	path := filepath.Join(t.TempDir(), "pfm.db")
	seedSeats(t, path, movedSeat("tmux-s1", "S1", "tmux", 100), movedSeat("herdr-s1", "S1", "herdr", 200))
	// A directory where the migration lock file goes makes the lock unopenable.
	must(t, os.Mkdir(path+".migrate.lock", 0o700))
	state := OpenSharedState(ctx, paths.Values{StateDB: path})
	defer func() { _ = state.Close() }()
	must(t, state.Degraded())
	if _, found, err := state.Seat(ctx, "tmux-s1"); err != nil || !found {
		t.Fatalf("stale tmux seat found=%v err=%v, want it kept", found, err)
	}
	want := "open migration lock " + path + ".migrate.lock: open " + path + ".migrate.lock: is a directory"
	expect(t, "repair warnings", []string{want})(openWarnings(recorder, "fleet.seats.repair_deferred"), nil)
}

// openWarnings lists the err text of every WARN record named event.
func openWarnings(recorder *obs.Recorder, event string) []string {
	var texts []string
	for _, record := range recorder.Records() {
		if record.Message == event && record.Level == "WARN" {
			text, _ := record.Field(obs.FieldErr)
			texts = append(texts, text.(string))
		}
	}
	return texts
}

// TestSharedOpenMigratesAtOpenUnderTheMigrationLock: an open that must add
// hidden.revision or rename reminders to schedules waits for the migration
// lock, so two first openers never both apply it; a file that already has both
// opens without the lock.
func TestSharedOpenMigratesAtOpenUnderTheMigrationLock(t *testing.T) {
	for _, test := range []struct {
		name  string
		seed  string
		waits bool
	}{
		{name: "missing column waits for the lock", seed: v3Schema, waits: true},
		{
			name: "a current file opens without it",
			seed: v3Schema + migrationV5 + migrationV6 + migrationV7 + fmt.Sprintf("PRAGMA user_version=%d;", SchemaVersion) + hiddenRevisionDDL + ";" + schedulesRenameDDL + ";" + scheduleOnceDDL + ";",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "pfm.db")
			seedSharedState(t, path, test.seed)
			if !test.waits {
				must(t, openState(t, path).Close())
			}
			release, err := LockMigration(ctx, path)
			must(t, err)
			// A held lock never releases: the deadline fires only once the open waits on it.
			fake := processClock(t)
			var heldErr, closeErr error
			if err := openUnderHeldLock(t, fake, 2*time.Second, func(waiting context.Context) error {
				held := OpenSharedState(waiting, paths.Values{StateDB: path})
				heldErr, closeErr = held.Degraded(), held.Close()
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			must(t, errors.Join(closeErr, release()))
			waited := heldErr != nil && strings.Contains(heldErr.Error(), "wait for migration lock")
			if waited != test.waits {
				t.Fatalf("open under a held migration lock: %v; want waited=%v", heldErr, test.waits)
			}
			wantColumns(t, openState(t, path), "hidden", "uuid", "hidden_at", "at_payload", "revision")
		})
	}
}

// retiredIssuesSeed is a current-version file still holding the retired issues ledger.
func retiredIssuesSeed(rows int) string {
	seed := v3Schema + migrationV5 + migrationV6 + migrationV7 + hiddenRevisionDDL + ";" + schedulesRenameDDL + ";" +
		scheduleOnceDDL + ";" + `
CREATE TABLE issues(id INTEGER PRIMARY KEY, at_ns INTEGER NOT NULL, title TEXT NOT NULL, detail TEXT NOT NULL);
CREATE INDEX issues_at ON issues(at_ns);
INSERT INTO hidden(uuid,hidden_at) VALUES('keep',77);
` + fmt.Sprintf("PRAGMA user_version=%d;", SchemaVersion)
	for row := range rows {
		seed += fmt.Sprintf("INSERT INTO issues(at_ns,title,detail) VALUES(%d,'filed','kept in the backup');", row)
	}
	return seed
}

const countIssueObjects = "SELECT count(*) FROM sqlite_master WHERE name LIKE 'issues%'"

// A row filed after the backup, by an older pfm still running, keeps the table:
// the drop recounts under its write lock and drops only the backed-up count.
func TestSharedIssuesDropRefusesARowFiledAfterItsBackup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pfm.db")
	seedSharedState(t, path, retiredIssuesSeed(1))
	db, err := sqlitedb.OpenReadWrite(path, time.Second)
	must(t, err)
	defer func() { _ = db.Close() }()
	expect(t, "drop with one unbacked row", false)(dropIssuesHolding(ctx, db, path, 0))
	wantScalar(t, db, countIssueObjects, 2)
	expect(t, "drop at the backed-up count", true)(dropIssuesHolding(ctx, db, path, 1))
	wantScalar(t, db, countIssueObjects, 0)
}

// A backup that cannot be written leaves the ledger in place and the store
// open: the cleanup warns and retries at the next open. Serial: obs.Test.
func TestSharedOpenKeepsTheIssuesTableWhenItsBackupFails(t *testing.T) {
	processClock(t)
	ctx, recorder := obs.Test(t)
	path := filepath.Join(t.TempDir(), "pfm.db")
	backup := path + ".bak-before-issues-drop"
	seedSharedState(t, path, retiredIssuesSeed(1))
	must(t, os.Mkdir(backup, 0o700))
	state := OpenSharedState(ctx, paths.Values{StateDB: path})
	must(t, errors.Join(state.Degraded(), state.Close()))
	want := "keep retired issues before their drop: backup " + path + ": " + backup + " is not a regular file"
	expect(t, "issues warnings", []string{want})(openWarnings(recorder, "fleet.issues.kept"), nil)
	db, err := sqlitedb.OpenReadOnly(path, time.Second)
	must(t, err)
	defer func() { _ = db.Close() }()
	wantScalar(t, db, countIssueObjects, 2)
	must(t, os.Remove(backup))
	retried := OpenSharedState(ctx, paths.Values{StateDB: path})
	must(t, errors.Join(retried.Degraded(), retried.Close()))
	wantScalar(t, db, countIssueObjects, 0)
}

// A read-only open never drops the ledger.
func TestSharedReadOnlyOpenLeavesTheIssuesTable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pfm.db")
	seedSharedState(t, path, retiredIssuesSeed(1))
	state := OpenSharedStateReadOnly(ctx, paths.Values{StateDB: path})
	must(t, state.Degraded())
	_, err := state.KilledAt(ctx)
	must(t, err)
	wantScalar(t, state.db, countIssueObjects, 2)
	must(t, state.Close())
}

// TestLockMigrationSerializesOpenersAndRemovesItsFile pins the cross-process
// guard: a second opener waits while the lock is held, gives up with its
// context, and acquires once the holder releases — which unlinks the lock file.
func TestLockMigrationSerializesOpenersAndRemovesItsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pfm.db")
	lockPath := path + ".migrate.lock"
	release, err := LockMigration(context.Background(), path)
	must(t, err)
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("held lock file: %v", err)
	}
	fake := processClock(t)
	var second func() error
	if err := openUnderHeldLock(t, fake, 50*time.Millisecond, func(waiting context.Context) (err error) {
		second, err = LockMigration(waiting, path)
		return err
	}); err == nil {
		if releaseErr := second(); releaseErr != nil {
			t.Error(releaseErr)
		}
		t.Fatal("second LockMigration acquired a held lock")
	} else if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "wait for migration lock") {
		t.Fatalf("second LockMigration error = %v, want a context-bounded wait", err)
	}
	must(t, release())
	wantNoFile(t, lockPath)
	again, err := LockMigration(context.Background(), path)
	if err != nil {
		t.Fatalf("LockMigration after release: %v", err)
	}
	must(t, again())
}
