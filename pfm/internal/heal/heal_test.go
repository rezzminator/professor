package heal

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"golang.org/x/sys/unix"
	_ "modernc.org/sqlite"

	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// codexJail builds a scratch Codex home: a state store, a history store, and
// the rollouts they point at. The real ~/.codex is never opened by a test —
// healing DELETES projection rows, and a fixture that could reach the live
// store is a fixture that can lose a chat.
type codexJail struct {
	t       *testing.T
	root    string
	stores  Stores
	history *sql.DB
}

const (
	healthyID      = "22222222-2222-4222-8222-222222222222"
	wedgedID       = "33333333-3333-4333-8333-333333333333"
	noncanonicalID = "66666666-6666-4666-8666-666666666666"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	must(t, os.WriteFile(path, []byte(content), 0o600))
}

func newCodexJail(t *testing.T) *codexJail {
	t.Helper()
	root := t.TempDir()
	// Two generations: the newest is the live one, and healing the wrong one
	// heals a store Codex no longer reads.
	writeFile(t, filepath.Join(root, "state_1.sqlite"), "")
	writeFile(t, filepath.Join(root, "thread_history_1.sqlite"), "")
	jail := &codexJail{t: t, root: root, stores: Stores{
		State:   filepath.Join(root, "state_2.sqlite"),
		History: filepath.Join(root, "thread_history_2.sqlite"),
		Root:    root,
	}}
	jail.state("CREATE TABLE threads (id TEXT PRIMARY KEY, rollout_path TEXT)")
	jail.history = openJailDB(t, jail.stores.History)
	t.Cleanup(func() { _ = jail.history.Close() })
	execJail(t, jail.history, `CREATE TABLE thread_history_projection_state (
		thread_id TEXT PRIMARY KEY, next_rollout_byte_offset INTEGER, next_rollout_ordinal INTEGER)`)
	execJail(t, jail.history, "CREATE TABLE thread_items (thread_id TEXT, ordinal INTEGER)")
	execJail(t, jail.history, "CREATE TABLE thread_turns (thread_id TEXT, ordinal INTEGER)")
	return jail
}

func openJailDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	database, err := sqlitedb.OpenReadWrite(path, 5*time.Second)
	must(t, err)
	database.SetMaxOpenConns(1)
	return database
}

func execJail(t *testing.T, database *sql.DB, statement string, args ...any) {
	t.Helper()
	if _, err := database.Exec(statement, args...); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

func (jail *codexJail) state(statement string, args ...any) {
	jail.t.Helper()
	database := openJailDB(jail.t, jail.stores.State)
	execJail(jail.t, database, statement, args...)
	must(jail.t, database.Close())
}

func (jail *codexJail) rollout(id string) string {
	return filepath.Join(jail.root, "sessions", "rollout-"+id+".jsonl")
}

// rec is one rollout line; ordinal "null" is a record carrying none.
func rec(ordinal, payload string) string {
	return `{"ordinal":` + ordinal + `,"type":"event_msg","payload":{"type":"` + payload + `"}}`
}

// records is one "message" line per ordinal, 62 bytes each with its newline.
func records(ordinals ...int) []string {
	lines := make([]string, 0, len(ordinals))
	for _, ordinal := range ordinals {
		lines = append(lines, rec(strconv.Itoa(ordinal), "message"))
	}
	return lines
}

// duplicate is openai/codex#38792: a resumed writer reused ordinal 2.
func duplicate() []string {
	lines := records(0, 1, 2, 2, 3, 4)
	lines[2], lines[3] = rec("2", "token_count"), rec("2", "thread_settings_applied")
	return lines
}

// thread registers id over a rollout of lines and sets its projection cursor
// past bytes into line at (len(lines) is the end of the file).
func (jail *codexJail) thread(id string, lines []string, at, past int, ordinal int64) {
	jail.t.Helper()
	offset := past
	for _, line := range lines[:at] {
		offset += len(line) + 1
	}
	writeFile(jail.t, jail.rollout(id), strings.Join(lines, "\n")+"\n")
	jail.state("INSERT INTO threads(id, rollout_path) VALUES(?, ?)", id, jail.rollout(id))
	jail.cursor(id, offset, ordinal)
}

func (jail *codexJail) cursor(id string, offset int, ordinal int64) {
	jail.t.Helper()
	execJail(jail.t, jail.history, "INSERT INTO thread_history_projection_state("+
		"thread_id, next_rollout_byte_offset, next_rollout_ordinal) VALUES(?,?,?)", id, offset, ordinal)
	execJail(jail.t, jail.history, "INSERT INTO thread_items(thread_id, ordinal) VALUES(?,?)", id, ordinal)
	execJail(jail.t, jail.history, "INSERT INTO thread_turns(thread_id, ordinal) VALUES(?,?)", id, ordinal)
}

// wedge is the 0.146.1 shape: the offset advanced, the ordinal did not.
func (jail *codexJail) wedge(id string) {
	jail.t.Helper()
	jail.thread(id, records(0, 1, 2), 2, 0, 1)
}

func (jail *codexJail) projectionRows(id string) int {
	jail.t.Helper()
	total := 0
	for _, table := range []string{"thread_history_projection_state", "thread_items", "thread_turns"} {
		var count int
		must(jail.t, jail.history.QueryRow("SELECT count(*) FROM "+table+" WHERE thread_id = ?", id).Scan(&count))
		total += count
	}
	return total
}

func (jail *codexJail) runner(now func() time.Time) *Runner {
	jail.t.Helper()
	runner, err := New(jail.root, now)
	must(jail.t, err)
	return runner
}

func (jail *codexJail) run(runner *Runner, options Options) Report {
	jail.t.Helper()
	report, err := runner.Run(context.Background(), options)
	must(jail.t, err)
	return report
}

func stamped() time.Time { return time.Unix(1800000000, 0) }

// FindStores takes the newest generation of each store.
func TestFindStoresTakesTheNewestGeneration(t *testing.T) {
	jail := newCodexJail(t)
	stores, err := FindStores(jail.root)
	if err != nil || stores != jail.stores {
		t.Fatalf("FindStores() = %+v, %v, want %+v", stores, err, jail.stores)
	}
	if _, err := FindStores(filepath.Join(jail.root, "nowhere")); err == nil {
		t.Fatal("FindStores() accepted a Codex home that is not there")
	}
}

// The verdicts are the whole diagnosis: each cursor shape has its own cause,
// a sweep changes nothing, and only a broken verdict is ever deleted. A
// noncanonical rollout would fail a rebuild from zero on the same record; an
// unscanned one "we failed to look", not "nothing there".
func TestEveryCursorShape(t *testing.T) {
	const noncanonicalNote = " — projection left alone; Codex >= 0.154.0 projects past it at this resume, " +
		"older Codex shows the chat short"
	healed := func(verdict string) string {
		return "pfm: " + wedgedID + " projection was " + verdict + " — rebuilding its full history from the rollout"
	}
	refused := func(clause string) string {
		return "pfm: " + wedgedID + " has a noncanonical rollout (" + clause + ")" + noncanonicalNote
	}
	stale := func(expects, has int, unprojected string) string {
		return fmt.Sprintf("expects ordinal %d, the file has %d; %s MB unprojected; ", expects, has, unprojected)
	}
	noOrdinal := records(0, 1, 0, 2, 3)
	noOrdinal[2] = rec("null", "token_count")
	unparseable := records(0, 1, 0, 2, 3)
	unparseable[2] = `{"ordinal":2,"type":"event_msg"`
	const (
		repeat     = "line 4 repeats ordinal 2 at offset 190 (event_msg/thread_settings_applied)"
		skip       = "line 3 skips to ordinal 3 at offset 124 (event_msg/message)"
		missing    = "line 3 carries no ordinal at offset 124 (event_msg/token_count)"
		garbled    = "line 3 is unparseable at offset 124"
		unreadable = "the rollout could not be scanned: "
	)
	for _, tt := range []struct {
		name    string
		lines   []string
		at      int
		past    int
		ordinal int64
		scanErr error // the scan's reader fails with this
		verdict Verdict
		detail  string // "{path}" is the rollout
		message string // what Thread says before a resume
	}{
		{
			name: "caught up", lines: records(0, 1, 2), at: 3, ordinal: 3,
			verdict: VerdictCaughtUp, detail: "186/186",
		},
		{
			name: "consistent", lines: records(0, 1, 2), at: 1, ordinal: 1,
			verdict: VerdictConsistent, detail: "62/186 ordinal 1",
		},
		{
			name: "stale cursor", lines: records(0, 1, 2), at: 2, ordinal: 1,
			verdict: VerdictWedged, detail: "expects ordinal 1, the file has 2; 0.0 MB unprojected",
			message: healed("WEDGED"),
		},
		{
			name: "cursor inside a record", lines: records(0, 1, 2), at: 1, past: 5, ordinal: 1,
			verdict: VerdictMidline, detail: "offset 67 sits inside a record of 186 bytes",
			message: healed("MIDLINE"),
		},
		{
			name: "duplicate ordinal", lines: duplicate(), at: 3, ordinal: 3,
			verdict: VerdictNoncanonical, detail: stale(3, 2, "0.0") + repeat, message: refused(repeat),
		},
		{
			name: "skipped ordinal", lines: records(0, 1, 3, 4), at: 3, ordinal: 3,
			verdict: VerdictNoncanonical, detail: stale(3, 4, "0.0") + skip, message: refused(skip),
		},
		{
			name: "record without an ordinal", lines: noOrdinal, at: 4, ordinal: 99,
			verdict: VerdictNoncanonical, detail: stale(99, 3, "0.0") + missing, message: refused(missing),
		},
		{
			name: "unparseable record", lines: unparseable, at: 4, ordinal: 99,
			verdict: VerdictNoncanonical, detail: stale(99, 3, "0.0") + garbled, message: refused(garbled),
		},
		{
			name: "unreadable rollout", lines: records(0, 1, 2), at: 2, ordinal: 1,
			scanErr: errors.New("disk fell off"), verdict: VerdictUnscanned,
			detail: "expects ordinal 1, the file has 2; 0.0 MB unprojected; " + unreadable +
				`scan "{path}" at byte 0: disk fell off`,
			message: "pfm: " + wedgedID + ` projection is wedged but its rollout could not be scanned (scan "{path}"` +
				" at byte 0: disk fell off) — left alone",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.scanErr != nil {
				original := openRollout
				t.Cleanup(func() { openRollout = original })
				openRollout = func(string) (io.ReadCloser, error) {
					return io.NopCloser(iotest.ErrReader(tt.scanErr)), nil
				}
			}
			build := func() (*codexJail, *strings.Replacer) {
				jail := newCodexJail(t)
				jail.thread(wedgedID, tt.lines, tt.at, tt.past, tt.ordinal)
				return jail, strings.NewReplacer("{path}", jail.rollout(wedgedID))
			}
			jail, expand := build()
			report, err := Sweep(context.Background(), jail.stores, "")
			must(t, err)
			if len(report.Threads) != 1 || report.Threads[0].Verdict != tt.verdict ||
				report.Threads[0].Detail != expand.Replace(tt.detail) || report.Totals[tt.verdict] != 1 {
				t.Fatalf(
					"Sweep() = %+v totals %v, want one %s %q",
					report.Threads,
					report.Totals,
					tt.verdict,
					tt.detail,
				)
			}
			if rows := jail.projectionRows(wedgedID); rows != 3 {
				t.Fatalf("a report deleted projection rows: %d remain, want 3", rows)
			}

			applied := jail.run(jail.runner(stamped), Options{Apply: true})
			broken := tt.verdict == VerdictWedged || tt.verdict == VerdictMidline
			wantRows, wantHealed, wantLeft := 3, "[]", "[]"
			if broken {
				wantRows, wantHealed = 0, "["+wedgedID+"]"
			}
			if tt.verdict == VerdictNoncanonical || tt.verdict == VerdictUnscanned {
				wantLeft = "[" + wedgedID + "]"
			}
			got := fmt.Sprintf("rows=%d healed=%v left=%v backup=%t", jail.projectionRows(wedgedID),
				applied.Healed, applied.LeftAlone, applied.BackupDir != "")
			if want := fmt.Sprintf(
				"rows=%d healed=%s left=%s backup=%t",
				wantRows,
				wantHealed,
				wantLeft,
				broken,
			); got != want {
				t.Fatalf("apply: %s, want %s", got, want)
			}

			jail, expand = build()
			message := Thread(context.Background(), jail.root, wedgedID)
			if want := expand.Replace(tt.message); message != want {
				t.Fatalf("Thread() = %q, want %q", message, want)
			}
			if rows := jail.projectionRows(wedgedID); rows != wantRows {
				t.Fatalf("Thread() left %d rows, want %d", rows, wantRows)
			}
		})
	}
}

// A rollout the state store does not name, or names and is gone, is nothing
// to repair.
func TestSweepWithoutARollout(t *testing.T) {
	jail := newCodexJail(t)
	gone := filepath.Join(jail.root, "sessions", "gone.jsonl")
	jail.state("INSERT INTO threads(id, rollout_path) VALUES(?, ?)", wedgedID, gone)
	jail.cursor(wedgedID, 0, 0)
	report, err := Sweep(context.Background(), jail.stores, "")
	must(t, err)
	if len(report.Threads) != 1 || report.Threads[0].Verdict != VerdictNoRollout || report.Threads[0].Detail != gone {
		t.Fatalf("Sweep() = %+v, want NO_ROLLOUT %s", report.Threads, gone)
	}
}

// --apply heals exactly the broken threads, backs up first, and a second run
// finds nothing to do.
func TestApplyHealsOnlyBrokenThreads(t *testing.T) {
	jail := newCodexJail(t)
	jail.thread(healthyID, records(0, 1, 2), 1, 0, 1)
	jail.wedge(wedgedID)
	jail.thread(noncanonicalID, duplicate(), 3, 0, 3)

	runner := jail.runner(stamped)
	report := jail.run(runner, Options{Apply: true})
	got := fmt.Sprintf("healed=%v left=%v rows=%d,%d,%d", report.Healed, report.LeftAlone,
		jail.projectionRows(healthyID), jail.projectionRows(wedgedID), jail.projectionRows(noncanonicalID))
	if want := "healed=[" + wedgedID + "] left=[" + noncanonicalID + "] rows=3,0,3"; got != want {
		t.Fatalf("Run(--apply): %s, want %s", got, want)
	}
	if report.BackupDir == "" {
		t.Fatal("a heal ran with no backup")
	}
	if _, err := os.Stat(filepath.Join(report.BackupDir, filepath.Base(jail.stores.History))); err != nil {
		t.Fatalf("the history store was not backed up: %v", err)
	}
	second := jail.run(runner, Options{Apply: true})
	if len(second.Healed) != 0 || second.BackupDir != "" {
		t.Fatalf("a second run healed %v, backup %q", second.Healed, second.BackupDir)
	}
}

// A thread another seat holds is never healed: Codex carries that cursor in
// memory and would write it back over the repair.
func TestLiveThreadsAreSkipped(t *testing.T) {
	jail := newCodexJail(t)
	jail.wedge(wedgedID)
	lockPath := filepath.Join(jail.root, "thread-writer-locks", wedgedID+".lock")
	writeFile(t, lockPath, "")
	lock := openLock(t, lockPath)
	must(t, unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB))
	if live, err := Live(jail.root, wedgedID); err != nil || !live {
		t.Fatalf("a held writer lock read as live=%t err=%v", live, err)
	}

	runner := jail.runner(nil)
	report := jail.run(runner, Options{Apply: true})
	if len(report.Healed) != 0 || fmt.Sprint(report.SkippedLive) != "["+wedgedID+"]" ||
		jail.projectionRows(wedgedID) != 3 {
		t.Fatalf("live thread: healed %v, skipped-live %v", report.Healed, report.SkippedLive)
	}
	message := Thread(context.Background(), jail.root, wedgedID)
	want := "pfm: " + wedgedID + " has a broken projection but another seat holds it — close that seat and resume again"
	if message != want {
		t.Fatalf("Thread() = %q, want %q", message, want)
	}

	must(t, unix.Flock(int(lock.Fd()), unix.LOCK_UN))
	if live, err := Live(jail.root, wedgedID); err != nil || live {
		t.Fatalf("a released lock read as live=%t err=%v", live, err)
	}
	if report = jail.run(runner, Options{Apply: true}); len(report.Healed) != 1 {
		t.Fatalf("healed = %v after the lock was released", report.Healed)
	}
}

func openLock(t *testing.T, path string) *os.File {
	t.Helper()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	must(t, err)
	t.Cleanup(func() {
		if err := file.Close(); err != nil {
			t.Errorf("close %s: %v", path, err)
		}
	})
	return file
}

// A healthy thread, an empty id and a home with no store are silent (the
// repairs: TestEveryCursorShape).
func TestThreadIsSilentUnlessItRepairs(t *testing.T) {
	jail := newCodexJail(t)
	jail.thread(healthyID, records(0, 1, 2), 1, 0, 1)
	jail.wedge(wedgedID)
	for _, tt := range []struct{ name, home, id string }{
		{"healthy thread", jail.root, healthyID},
		{"empty id", jail.root, ""},
		{"home with no thread store", t.TempDir(), wedgedID},
	} {
		if message := Thread(context.Background(), tt.home, tt.id); message != "" {
			t.Fatalf("%s reported %q", tt.name, message)
		}
	}
	if rows := jail.projectionRows(wedgedID); rows != 3 {
		t.Fatal("healing one thread touched another")
	}
}
