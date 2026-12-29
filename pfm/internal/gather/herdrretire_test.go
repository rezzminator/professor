package gather

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

const (
	retirePaneGone  = `{"error":{"code":"pane_not_found","message":"pane not found"}}`
	retireLostNote  = "retired by pfm scan: saved supervisor exited; resume recipe retained"
	retireDeadLabel = "HERDR DEAD"
	failedBirthNote = "retired by pfm scan: birth failed: it names no pane"
)

// retireListing holds one pane that is none of the retiring seats'.
var retireListing = listAnswer(paneJSON("w1:p1", "other", ""))

// noSupervisor is a process table holding the pane shell alone.
func noSupervisor() *fakeProcFS { return hostProcs(nil) }

// A seat never stamped with its supervisor, its pane gone from its server, is
// proved dead from the one listing the proof read.
func TestProveHerdrSeatListsOnceForAnUnboundSeat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := closing(t, fleetdb.OpenSharedStateMemory(ctx))
	server := herdrSplit(t, retireListing, retirePaneGone)
	seat := chatSeat("old", server.socket, "w1:p9", "", 0)
	seat.SessionID, seat.Engine = "", ""
	putSeats(t, db, seat)
	_, owned, err := ProveHerdrSeat(ctx, db, &fakeProcFS{}, seat)
	if owned || err != nil {
		t.Fatalf("ProveHerdrSeat = owned %t, %v; want a dead seat", owned, err)
	}
	if lists, gets := server.count("pane.list"), server.count("pane.get"); lists != 1 || gets != 1 {
		t.Fatalf("pane.list asked %d times and pane.get %d, want 1 and 1", lists, gets)
	}
}

// A writable scan that proves a seat dead retires it once; the next scan
// skips it and sends Herdr no pane.get for it. Both proofs retire: a seat
// with no saved supervisor (pane absent, refused, no supervisor anywhere) and
// one whose saved supervisor's pid and kernel birth are gone.
func TestProvedListingRetiresDeadSeatOnce(t *testing.T) {
	t.Parallel()
	server := herdrSplit(t, retireListing, retirePaneGone)
	db, _ := openState(t,
		chatSeat("legacy", server.socket, "w1:p9", "", 0),
		chatSeat("hosted", server.socket, "w1:p8", "gone", 30),
	)
	for scan := 1; scan <= 2; scan++ {
		seats, err := db.Seats(context.Background())
		must(t, err)
		rows := listSeats(db, noSupervisor(), false, seats...)
		if scan == 2 {
			if len(rows) != 0 {
				t.Fatalf("second scan probed retired seats again: %+v", rows)
			}
			break
		}
		if len(rows) != 2 {
			t.Fatalf("first scan rows=%+v", rows)
		}
		for _, row := range rows {
			if row.Seat.State != "lost" || row.Err == nil || !strings.Contains(row.Err.Error(), retireDeadLabel) ||
				strings.Contains(row.Err.Error(), "retire dead seat") {
				t.Fatalf("dead seat row: %+v err=%v", row.Seat, row.Err)
			}
		}
	}
	if got := server.count("pane.get"); got != 1 {
		t.Fatalf("pane.get sent %d times over two scans, want 1", got)
	}
	for _, id := range []string{"legacy", "hosted"} {
		if stored := storedSeat(t, db, id); stored.State != "lost" || stored.LostNote != retireLostNote {
			t.Fatalf("seat %s not retired: %+v", id, stored)
		}
	}
}

// pidsUnreadableProc cannot enumerate the process table: supervisor absence
// is unknown, never proven.
type pidsUnreadableProc struct{ *fakeProcFS }

func (pidsUnreadableProc) PIDs() ([]int, error) { return nil, fs.ErrPermission }

// Death not positively proved, or proved for a seat an end or reload owns,
// never retires the durable row.
func TestProvedListingNeverRetiresUnprovedDeath(t *testing.T) {
	t.Parallel()
	running := &fakeProcFS{processes: map[int]fakeProcess{50: supervisor("legacy", 1)}}
	for _, tc := range []struct {
		name    string
		get     string
		proc    ProcFS
		pending bool
		dead    bool
	}{
		{name: "other-refusal", get: `{"error":{"code":"internal","message":"boom"}}`, proc: noSupervisor()},
		{
			name: "pane-answers", proc: noSupervisor(),
			get: `{"result":{"type":"pane_info","pane":{"pane_id":"w1:p9","workspace_id":"w1","terminal_id":"t"}}}`,
		},
		{name: "supervisor-present", get: retirePaneGone, proc: running},
		{name: "proc-unreadable", get: retirePaneGone, proc: pidsUnreadableProc{noSupervisor()}},
		{name: "end-pending", get: retirePaneGone, proc: noSupervisor(), dead: true, pending: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := herdrSplit(t, retireListing, tc.get)
			seat := chatSeat("legacy", server.socket, "w1:p9", "", 0)
			seat.EndPending, seat.UpdatedAt = tc.pending, time.Now().Unix()
			db, _ := openState(t, seat)
			rows := listSeats(db, tc.proc, false, seat)
			if len(rows) != 1 || rows[0].Err == nil ||
				strings.Contains(rows[0].Err.Error(), retireDeadLabel) != tc.dead {
				t.Fatalf("row=%+v (want dead=%t)", rows, tc.dead)
			}
			if stored := storedSeat(t, db, seat.SeatID); stored != seat {
				t.Fatalf("unproved death retired the seat: %+v want %+v", stored, seat)
			}
		})
	}
}

// A dead live row retires, one whose end never finished once that end's grace is over; a row no longer
// live, or whose end may still finish, never does. No parallel: the grace reads the process clock.
func TestRetireDeadHerdrSeatState(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	testwait.ProcessClock(t, clock.NewFake(now))
	const orphanNote = "retired by pfm scan: saved supervisor exited before its end finished; resume recipe retained"
	for _, tc := range []struct {
		name    string
		state   string
		pending bool
		age     time.Duration
		note    string
		retired bool
	}{
		{name: "live-row", state: "live", note: retireLostNote, retired: true},
		{name: "failed-row", state: "failed"},
		{name: "end just recorded", state: "live", pending: true},
		{name: "end inside its grace", state: "live", pending: true, age: 2*time.Minute - time.Second},
		{name: "end at its grace", state: "live", pending: true, age: 2 * time.Minute, note: orphanNote, retired: true},
		{name: "end past its grace", state: "live", pending: true, age: time.Hour, note: orphanNote, retired: true},
		{name: "end stamped just ahead of a stepped-back clock", state: "live", pending: true, age: -time.Minute},
		{name: "end stamped a grace ahead", state: "live", pending: true, age: -2 * time.Minute, note: orphanNote, retired: true},
		{name: "failed row with an old end", state: "failed", pending: true, age: time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seat := chatSeat("born", "/tmp/herdr.sock", "", "", 0)
			seat.State, seat.HerdrWorkspace, seat.UpdatedAt = tc.state, "w1", now.Add(-tc.age).Unix()
			seat.EndPending = tc.pending
			if tc.state != "live" {
				seat.LostNote = "kept"
			}
			db, _ := openState(t, seat)
			got, err := retireDeadHerdrSeat(context.Background(), db, seat, herdrHostExited)
			must(t, err)
			stored := storedSeat(t, db, seat.SeatID)
			want := seat
			if tc.retired {
				want.State, want.LostNote, want.EndPending = "lost", tc.note, false
			}
			if stored != want || got != stored {
				t.Fatalf("stored %+v returned %+v, want %+v", stored, got, want)
			}
		})
	}
}

// unreadableHostProc models a saved supervisor whose kernel birth cannot be
// read: unknown evidence, never positive death.
type unreadableHostProc struct {
	ProcFS
	pid int
}

func (proc unreadableHostProc) Stat(pid int) (ProcStat, error) {
	if pid == proc.pid {
		return ProcStat{}, fs.ErrPermission
	}
	return proc.ProcFS.Stat(pid)
}

func TestProvedListingRetiresDeadSeatOnly(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		t.Run(fmt.Sprintf("read-only=%t", readOnly), func(t *testing.T) {
			t.Parallel()
			ctx, recorder := obs.Test(t)
			// The dead seat's old pane id now hosts a recycled occupant.
			socket := herdrOwner(t, listAnswer(
				paneJSON("w1:p1", "healthy", "/jail/healthy"),
				paneJSON("w1:p2", "recycled", "/jail/recycled"),
				paneJSON("w1:p3", "unknown", "/jail/unknown"),
			), "w1:p1", 10).socket
			// Beside them: a seat ended while the listing reads it, and two seats
			// on a Herdr server that is gone, one whose supervisor died with it.
			gone := chatSeat("gone", socket, "w1:p4", "gone", 20)
			stopped := filepath.Join(testjail.ShortRoot(t), "stopped.sock")
			// Each on a server of its own, whose one pane runs shell 10 and no seat-host of the seat.
			unbound := func(id string, updated time.Time) fleetdb.Seat {
				own := herdrOwner(t, listAnswer(paneJSON("w1:p1", id, "/jail/"+id)), "w1:p1", 10)
				s := chatSeat(id, own.socket, "w1:p1", id, 0)
				s.UpdatedAt = updated.Unix()
				return s
			}
			past := time.Now().Add(-herdrStartGrace - time.Minute)
			own := herdrOwner(t, listAnswer(paneJSON("w1:p1", "exiting", "/jail/exiting")), "w1:p1", 10)
			exiting := chatSeat("exiting", own.socket, "w1:p1", "exiting", 80)
			seats := []fleetdb.Seat{
				chatSeat("healthy", socket, "w1:p1", "healthy", 20),
				chatSeat("dead", socket, "w1:p2", "dead-terminal", 30),
				chatSeat("unknown", socket, "w1:p3", "unknown", 40),
				chatSeat("stopped-dead", stopped, "w2:p1", "stopped-dead", 50),
				chatSeat("stopped-alive", stopped, "w2:p2", "stopped-alive", 20),
				// A birth that reserved its row and never got a pane.
				chatSeat("stale-reserved", socket, "", "", 0),
				// Its pane is closed and its supervisor has not exited yet.
				chatSeat("closed", socket, "w1:p6", "closed", 70),
				// Its saved supervisor is exiting: the kernel has dropped its argv and not reaped it yet.
				exiting,
				// Two seats whose listed pane runs no seat-host of theirs: one bound inside its start window, its
				// seat-host not started yet; one long past it, its supervisor gone from a pane that still runs.
				unbound("starting", time.Now()),
				unbound("orphaned", past),
			}
			db, values := openState(t, append([]fleetdb.Seat{gone}, seats...)...)
			probed := probeHerdrSeatRows(ctx, append([]fleetdb.Seat{gone}, seats...))
			must(t, db.DeleteSeat(ctx, gone.SeatID))
			processes := hostProcs(map[int]string{20: "healthy"})
			processes.processes[70] = supervisor("closed", 1)
			processes.processes[80] = fakeProcess{stat: ProcStat{ParentPID: 10, StartTime: 9}}
			proofDB := db
			if readOnly {
				proofDB = readOnlyState(t, values)
			}
			rows := proveHerdrSeats(ctx, proofDB, unreadableHostProc{pid: 40, ProcFS: processes}, probed, readOnly)
			var listed []string
			for _, row := range rows {
				listed = append(listed, row.Seat.SeatID)
			}
			// A reservation that names no pane is a failed birth: never listed.
			want := "healthy dead unknown stopped-dead stopped-alive closed exiting orphaned"
			if strings.Join(listed, " ") != want {
				t.Fatalf("listed seats %q, want %q", listed, want)
			}
			want = "HERDR DEAD closed: pane closed; saved supervisor 70 has not exited"
			if rows[5].Err == nil || rows[5].Err.Error() != want || rows[5].Seat.State != "lost" {
				t.Fatalf("seat whose pane is closed under a running supervisor = %+v, want lost with %q", rows[5], want)
			}
			want = "HERDR DEAD exiting: saved supervisor exited"
			if rows[6].Err == nil || rows[6].Err.Error() != want {
				t.Fatalf("seat whose supervisor is exiting = %+v, want %q", rows[6], want)
			}
			want = "HERDR ERROR " + seats[len(seats)-1].HerdrSocket + ": seat orphaned supervisor ownership unproved: " +
				"its pane runs no seat-host past the 2m0s start window"
			if rows[7].Err == nil || rows[7].Err.Error() != want || rows[7].Seat.State != "live" {
				t.Fatalf("seat whose pane runs no seat-host past its start window = %+v,\nwant live with %q",
					rows[7], want)
			}
			// A writable listing retires the failed birth and says so once; a read-only one leaves it be.
			var warned []string
			for _, record := range recorder.Records() {
				if record.Message == "gather.herdr.birth_failed" {
					seat, _ := record.Field(obs.FieldSeat)
					warned = append(warned, fmt.Sprintf("%s %v", record.Level, seat))
				}
			}
			wantWarned := map[bool]string{false: "WARN stale-reserved", true: ""}[readOnly]
			if strings.Join(warned, ",") != wantWarned {
				t.Fatalf("failed-birth records %q, want %q:\n%s", warned, wantWarned, recorder.Raw())
			}
			healthy, dead, unknown := rows[0], rows[1], rows[2]
			stoppedDead, stoppedAlive := rows[3], rows[4]
			goneNote := "Herdr socket " + stopped + " is gone and the seat's supervisor with it"
			if want := "HERDR DEAD stopped-dead: " + goneNote; stoppedDead.Err == nil ||
				stoppedDead.Err.Error() != want || stoppedDead.Seat.State != "lost" {
				t.Fatalf("seat whose Herdr server and supervisor are gone = %+v, want lost with %q", stoppedDead, want)
			}
			if stoppedAlive.Err == nil || stoppedAlive.Seat.State != "live" ||
				!strings.HasPrefix(stoppedAlive.Err.Error(), "HERDR UNREACHABLE "+stopped+": ") {
				t.Fatalf("seat on a silent socket with its supervisor alive = %+v, want live and unreachable",
					stoppedAlive)
			}
			if healthy.Err != nil || healthy.Seat.State != "live" || healthy.CWD != "/jail/healthy" {
				t.Fatalf("healthy seat lost beside a dead one: %+v", healthy)
			}
			if dead.Err == nil || !strings.Contains(dead.Err.Error(), "HERDR DEAD dead") {
				t.Fatalf("dead seat diagnostic lost: %+v", dead)
			}
			if dead.Seat.State == "live" {
				t.Fatalf("positively dead seat still presents as live: %+v", dead.Seat)
			}
			if dead.CWD != "" || dead.Seat.HerdrTerminalID != "dead-terminal" || dead.Seat.HerdrPane != "w1:p2" {
				t.Fatalf("dead seat imported recycled pane metadata: %+v", dead)
			}
			if unknown.Err == nil || !strings.Contains(unknown.Err.Error(), "HERDR ERROR") ||
				unknown.Seat.State != "live" || unknown.CWD != "" {
				t.Fatalf("unknown ownership classified as dead or healthy: %+v", unknown)
			}
			for _, seat := range seats {
				state, note := "live", ""
				switch {
				case readOnly:
				case seat.SeatID == "dead", seat.SeatID == "exiting":
					state, note = "lost", retireLostNote
				case seat.SeatID == "stopped-dead":
					state, note = "lost", "retired by pfm scan: "+goneNote+"; resume recipe retained"
				case seat.SeatID == "stale-reserved":
					state, note = "failed", failedBirthNote
				}
				if stored := storedSeat(t, db, seat.SeatID); stored.State != state || stored.LostNote != note {
					t.Fatalf("listing retire of %s: %+v, want state %q note %q", seat.SeatID, stored, state, note)
				}
			}
		})
	}
}

// The listing reads its seats, then one pane.list per socket, and each proof reads the seat's row and asks
// Herdr again: a pane born in between is one the snapshot never held, a pane closed in between is one
// Herdr no longer knows.
func TestProvedListingReadsAgainWhenItsSnapshotIsStale(t *testing.T) {
	t.Parallel()
	listed := paneJSON("w1:p1", "its-terminal", "/jail/chat")
	const proved = "live <nil> cwd=/jail/chat terminal=its-terminal supervisor=20"
	// askedAgain serves first once, then pane w1:p1 under shell 10.
	askedAgain := func(first string) func(*testing.T) *herdrServer {
		return func(t *testing.T) *herdrServer {
			asked := 0
			return fakeHerdr(t, func(method, _ string) string {
				if method == "pane.list" {
					return listAnswer(listed)
				}
				asked++
				if asked == 1 {
					return first
				}
				return processInfo("w1:p1", 10)
			})
		}
	}
	for _, test := range []struct {
		name     string
		snapshot string // what the listing read first
		socket   func(*testing.T) *herdrServer
		host     int // the seat's saved supervisor
		want     string
	}{
		{
			name: "a pane born after the snapshot is proved", snapshot: paneList(), want: proved,
			socket: func(t *testing.T) *herdrServer { return herdrOwner(t, listAnswer(listed), "w1:p1", 10) },
		},
		{
			name: "a pane closed after the snapshot is lost", snapshot: paneList(listed), host: 20,
			socket: func(t *testing.T) *herdrServer { return herdrSplit(t, listAnswer(), retirePaneGone) },
			want:   "lost HERDR DEAD chat: pane closed; saved supervisor 20 has not exited cwd= terminal= supervisor=20",
		},
		{
			name: "a pane answering with no shell while its supervisor runs is asked again", snapshot: paneList(listed),
			host: 20, socket: askedAgain(processInfo("w1:p1", 0)), want: proved,
		},
		{
			name: "a pane answering for another pane while its supervisor runs is asked again", snapshot: paneList(listed),
			host: 20, socket: askedAgain(processInfo("w2:p1", 10)), want: proved,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			seat := chatSeat("chat", test.socket(t).socket, "w1:p1", "", test.host)
			db, _ := openState(t, seat)
			probed := probeHerdrSeatRows(ctx, []fleetdb.Seat{seat})
			probed[0].snapshot = herdrListingFixture(t, test.snapshot)
			rows := proveHerdrSeats(ctx, db, hostProcs(map[int]string{20: "chat"}), probed, false)
			if len(rows) != 1 {
				t.Fatalf("listed %d rows, want the one seat: %+v", len(rows), rows)
			}
			got := fmt.Sprintf("%s %v cwd=%s terminal=%s supervisor=%d", rows[0].Seat.State, rows[0].Err,
				rows[0].CWD, rows[0].Seat.HerdrTerminalID, rows[0].Seat.SeatHostPID)
			if got != test.want {
				t.Fatalf("listed as %q, want %q", got, test.want)
			}
		})
	}
}

// proofSeat is the seat of the two settling tests.
func proofSeat() fleetdb.Seat {
	seat := chatSeat("s", "/jail/herdr.sock", "w1:p1", "t1", 0)
	seat.Engine = "cx"
	return seat
}

// rowChangedDuringProof stores seat, reads it as a listing does, then leaves
// the row as stored (nil: deleted).
func rowChangedDuringProof(t *testing.T, db *fleetdb.Store, seat fleetdb.Seat, stored *fleetdb.Seat) fleetdb.Seat {
	t.Helper()
	ctx := context.Background()
	must(t, db.DeleteSeat(ctx, seat.SeatID), db.PutSeat(ctx, seat))
	read := storedSeat(t, db, seat.SeatID)
	switch {
	case stored == nil:
		must(t, db.DeleteSeat(ctx, seat.SeatID))
	case *stored != seat:
		putSeats(t, db, *stored)
	}
	return read
}

func TestSettleHerdrProofJudgesAFailedProofByTheRowAfterIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, _ := openState(t)
	seat := proofSeat()
	stamped := seat
	stamped.SeatHostPID, stamped.SeatHostStart = 1460, 9
	taken := seat
	taken.Engine = "cc"
	refused := errors.New(
		`persist proved seat s: update seat "s": seat no longer exists or Herdr pane is already owned`,
	)
	for _, test := range []struct {
		name   string
		stored *fleetdb.Seat // the row after the first proof; nil: deleted during it
		first  error         // the first proof's failure; nil: it proved the seat
		proved []string      // the seats the proof ran on, by supervisor pid
		want   string
	}{
		{name: "a proved seat is proved once", stored: &seat, proved: []string{"0"}, want: "owned <nil>"},
		{
			name: "a failed proof of an unchanged row stays its failure", stored: &seat, first: refused,
			proved: []string{"0"}, want: "unowned " + refused.Error(),
		},
		{
			name: "a seat deleted during its proof is gone", first: refused,
			proved: []string{"0"}, want: "unowned seat s ownership changed or disappeared",
		},
		{
			name: "a seat taken by another engine during its proof is gone", stored: &taken, first: refused,
			proved: []string{"0"}, want: "unowned seat s ownership changed or disappeared",
		},
		{
			name: "a seat its birth stamped during the proof is proved again as it stands", stored: &stamped,
			first: refused, proved: []string{"0", "1460"}, want: "owned <nil>",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			// The listing proves the row as it read it; the change lands while the first proof runs.
			read := rowChangedDuringProof(t, db, seat, test.stored)
			var proved []string
			_, owned, err := settleHerdrProof(ctx, db, read, func(on fleetdb.Seat) (fleetdb.Seat, bool, error) {
				proved = append(proved, fmt.Sprint(on.SeatHostPID))
				if len(proved) == 1 && test.first != nil {
					return on, false, test.first
				}
				return on, true, nil
			})
			got := map[bool]string{true: "owned", false: "unowned"}[owned] + " " + fmt.Sprint(err)
			if got != test.want || !slices.Equal(proved, test.proved) {
				t.Fatalf("settled %q after proofs on supervisors %v, want %q after %v",
					got, proved, test.want, test.proved)
			}
		})
	}
}

func TestHerdrProofWriteRefusedJudgesTheRowAfterTheRefusal(t *testing.T) {
	t.Parallel()
	db, _ := openState(t)
	seat := proofSeat()
	ending := seat
	ending.EndPending = true
	refused := errors.New(`update seat "s": seat no longer exists or Herdr pane is already owned`)
	const failure = "persist proved seat s: persist native ownership proof\n" +
		`update seat "s": seat no longer exists or Herdr pane is already owned`
	for _, test := range []struct {
		name   string
		stored *fleetdb.Seat // the row after the refusal; nil: deleted
		want   string
		stale  bool
	}{
		// The pane another live seat owns refused a write over an unchanged row: a fault, never stale.
		{name: "an unchanged row keeps the persistence failure", stored: &seat, want: failure},
		{
			name: "a row an end intent changed is a stale proof", stored: &ending,
			want: failure + ": seat changed during its proof", stale: true,
		},
		{name: "a deleted row is the seat gone", want: "seat s ownership changed or disappeared"},
	} {
		t.Run(test.name, func(t *testing.T) {
			read := rowChangedDuringProof(t, db, seat, test.stored)
			got := herdrProofWriteRefused(context.Background(), db, read, refused)
			stale := errors.Is(got, herdr.ErrOwnershipStale)
			persisted := errors.Is(got, ErrHerdrProofPersistence)
			if got.Error() != test.want || stale != test.stale || persisted != (test.stored != nil) {
				t.Fatalf("refused write judged %q stale=%t persistence=%t, want %q stale=%t persistence=%t",
					got, stale, persisted, test.want, test.stale, test.stored != nil)
			}
		})
	}
}
