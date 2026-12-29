package gather

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
)

func TestProbeHerdrSeatsReusesSocketFailure(t *testing.T) {
	t.Parallel()
	// The peer hangs up on every connection: a socket failure that costs no
	// I/O timeout, so the count alone tells a reused failure from a re-dial.
	server := fakeHerdr(t, func(string, string) string { return "" })
	rows := probeHerdrSeatRows(context.Background(), []fleetdb.Seat{
		herdrSeat("one", server.socket, "w1:p1"), herdrSeat("two", server.socket, "w1:p2"),
	})
	if len(rows) != 2 || rows[0].Err == nil || rows[1].Err == nil || server.total() != 1 {
		t.Fatalf("socket failure multiplied per seat: rows=%+v requests=%d", rows, server.total())
	}
}

func TestProbeHerdrSeatsDistinguishesAnsweredErrors(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ name, response, detail string }{
		{"missing-pane-refusal", `{"error":{"code":"pane_not_found","message":"pane not found"}}`, "pane_not_found: pane not found"},
		{"invalid-params", `{"error":{"code":"invalid_params","message":"invalid pane id"}}`, "invalid_params: invalid pane id"},
		{"malformed-envelope", `{`, "decode response"},
		{"wrong-list-type", `{"result":{"type":"surprise","panes":[]}}`, "want pane_list"},
		{"missing-list", `{"result":{"type":"pane_list"}}`, "panes"},
		{"null-list", `{"result":{"type":"pane_list","panes":null}}`, "panes"},
		{"missing-pane", listAnswer(), "pane_not_found"},
		{"missing-pane-id", listAnswer(`{"cwd":"/jail/shell"}`), "pane_id"},
		{"duplicate-pane-id", listAnswer(`{"pane_id":"w6:p3"}`, `{"pane_id":"w6:p3"}`), "duplicate pane_id"},
		{"invalid-cwd", listAnswer(`{"pane_id":"w6:p3","cwd":12}`), "decode"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			server := fakeHerdr(t, func(method, _ string) string {
				if method != "pane.list" {
					return `{"error":{"code":"invalid_method","message":"expected pane.list"}}`
				}
				return test.response
			})
			rows := probeHerdrSeatRows(context.Background(), []fleetdb.Seat{
				herdrSeat("failed", server.socket, "w6:p3"), herdrSeat("also-failed", server.socket, "w6:p4"),
			})
			if len(rows) != 2 {
				t.Fatalf("probe rows=%+v", rows)
			}
			if rows[0].Err == nil || !strings.HasPrefix(rows[0].Err.Error(), "HERDR ERROR "+server.socket+":") ||
				!strings.Contains(rows[0].Err.Error(), test.detail) {
				t.Fatalf("answered error mislabeled: %v; want HERDR ERROR and %q", rows[0].Err, test.detail)
			}
			if rows[1].Err == nil || server.total() != 1 {
				t.Fatalf("socket error was not cached visibly: rows=%+v requests=%d", rows, server.total())
			}
		})
	}
}

// One pane.list per socket whatever the seat count; a tmux seat and a lost one
// are no native seat; a dead socket is unreachable, a missing pane answered.
func TestProbeHerdrSeatsListsOncePerSocket(t *testing.T) {
	t.Parallel()
	a := herdrSplit(t, listAnswer(`{"pane_id":"w6:p3","foreground_cwd":"/jail/foreground","cwd":"/jail/shell"}`), "")
	b := herdrSplit(t, listAnswer(`{"pane_id":"w7:p4","foreground_cwd":null,"cwd":"/jail/other"}`), "")
	seats := []fleetdb.Seat{}
	for i := range 40 {
		seats = append(seats,
			herdrSeat(fmt.Sprintf("a-%d", i), a.socket, "w6:p3"),
			herdrSeat(fmt.Sprintf("b-%d", i), b.socket, "w7:p4"),
		)
	}
	deadSocket := filepath.Join(t.TempDir(), "dead.sock")
	seats = append(seats,
		herdrSeat("gone", a.socket, "w6:p9"),
		herdrSeat("dead", deadSocket, "w6:p1"),
		fleetdb.Seat{SeatID: "tmux", Backend: "tmux", State: "live"},
		fleetdb.Seat{SeatID: "lost", Backend: "herdr", State: "lost"},
	)
	rows := probeHerdrSeatRows(context.Background(), seats)
	if len(rows) != 82 {
		t.Fatalf("healthy plus failed rows=%d; want 82", len(rows))
	}
	for i, row := range rows[:80] {
		want := "/jail/foreground"
		if i%2 != 0 {
			want = "/jail/other"
		}
		if row.Err != nil || row.CWD != want || row.Seat.SeatID != seats[i].SeatID {
			t.Fatalf("healthy row %d=%+v; want cwd=%q", i, row, want)
		}
	}
	if rows[80].Seat.SeatID != "gone" || rows[81].Seat.SeatID != "dead" ||
		rows[80].Err == nil || !strings.Contains(rows[80].Err.Error(), "HERDR ERROR "+a.socket+": pane_not_found") ||
		rows[81].Err == nil || !strings.Contains(rows[81].Err.Error(), "HERDR UNREACHABLE "+deadSocket) {
		t.Fatalf("missing pane and dead socket collapsed: missing=%+v dead=%+v", rows[80], rows[81])
	}
	if a.total() != 1 || b.total() != 1 {
		t.Fatalf("enumeration multiplied by seats: a=%d b=%d; want 1 each", a.total(), b.total())
	}
}

func TestProvedListingKeepsMovedSupervisor(t *testing.T) {
	t.Parallel()
	for _, readOnly := range []bool{false, true} {
		t.Run(fmt.Sprint(readOnly), func(t *testing.T) {
			t.Parallel()
			server := herdrOwner(t, listAnswer(paneJSON("w8:p4", "stable", "/jail/project")), "w8:p4", 10)
			seat := chatSeat("owner", server.socket, "w1:p1", "stable", 20)
			db, values := openState(t, seat)
			proofDB := db
			if readOnly {
				proofDB = readOnlyState(t, values)
			}
			rows := listSeats(proofDB, hostProcs(map[int]string{20: "owner"}), readOnly, seat)
			if len(rows) != 1 || rows[0].Err != nil || rows[0].Seat.HerdrPane != "w8:p4" ||
				rows[0].CWD != "/jail/project" {
				t.Fatalf("moved listing=%+v", rows)
			}
			wantPane := "w8:p4"
			if readOnly {
				wantPane = "w1:p1"
			}
			if stored := storedSeat(t, db, seat.SeatID); stored.HerdrPane != wantPane {
				t.Fatalf("durable moved listing=%+v, want pane %s", stored, wantPane)
			}
		})
	}
}

func TestProveHerdrSeatReadOnlyUnchangedOwnership(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name            string
		moved, metadata bool
		write, pending  bool
		deleted         bool // the seat ended during the proof: its row is gone
	}{
		{name: "unchanged"},
		{name: "moved", moved: true},
		{name: "concurrent-metadata", metadata: true},
		{name: "moved-concurrent-metadata", moved: true, metadata: true, write: true},
		{name: "moved-concurrent-end", moved: true, pending: true, write: true},
		{name: "unchanged-concurrent-end", pending: true},
		{name: "moved-concurrent-delete", moved: true, deleted: true, write: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			writer, values := openState(t)
			pane := "w1:p1"
			if scenario.moved {
				pane = "w9:p2"
			}
			var seat fleetdb.Seat
			server := herdrOwner(t, listAnswer(paneJSON(pane, "stable", "")), pane, 10, func() {
				if scenario.metadata || scenario.pending {
					next := seat
					if scenario.metadata {
						next.State = "failed"
					}
					next.EndPending = scenario.pending
					if err := writer.UpdateSeat(ctx, seat, next); err != nil {
						t.Error(err)
					}
				}
				if scenario.deleted {
					if err := writer.DeleteSeat(ctx, seat.SeatID); err != nil {
						t.Error(err)
					}
				}
			})
			seat = chatSeat("owner", server.socket, "w1:p1", "stable", 20)
			seat.SessionID, seat.Engine = "", ""
			putSeats(t, writer, seat)
			proofDB := readOnlyState(t, values)
			if scenario.write {
				proofDB = writer
			}
			got, owned, err := ProveHerdrSeat(ctx, proofDB, hostProcs(map[int]string{20: "owner"}), seat)
			if scenario.deleted {
				const want = "seat owner ownership changed or disappeared"
				if err == nil || err.Error() != want || !errors.Is(err, ErrHerdrSeatGone) ||
					errors.Is(err, ErrHerdrProofPersistence) || owned {
					t.Fatalf("seat ended during the proof: owned=%t err=%v, want %q", owned, err, want)
				}
				return
			}
			if scenario.pending {
				// A refused write over a row an end intent changed is a stale proof, never a fault.
				if stale := errors.Is(err, herdr.ErrOwnershipStale); stale != scenario.write {
					t.Fatalf("concurrent end: stale=%t, want %t: %v", stale, scenario.write, err)
				}
				if err == nil || owned {
					t.Fatalf(
						"concurrent end intent accepted as proved owner: owned=%t seat=%+v err=%v",
						owned,
						got,
						err,
					)
				}
				return
			}
			want := seat
			if scenario.metadata {
				want.State = "failed"
			}
			if scenario.write {
				want.HerdrPane = pane
				want.HerdrWorkspace, _, _ = strings.Cut(pane, ":")
			}
			if (!scenario.moved || scenario.write) && (err != nil || !owned || got != want) {
				t.Fatalf("unchanged ownership rejected or metadata lost: owned=%t seat=%+v want=%+v err=%v",
					owned, got, want, err)
			}
			if scenario.moved && !scenario.write && (!errors.Is(err, ErrHerdrProofPersistence) ||
				errors.Is(err, herdr.ErrOwnershipStale) || owned) {
				t.Fatalf("unpersisted move accepted through read-only state: owned=%t seat=%+v err=%v", owned, got, err)
			}
		})
	}
}

type recyclingHerdrProofProc struct {
	ProcFS
	hostReads int
}

func (proc *recyclingHerdrProofProc) Stat(pid int) (ProcStat, error) {
	stat, err := proc.ProcFS.Stat(pid)
	if pid == 20 {
		proc.hostReads++
		if proc.hostReads >= 3 {
			stat.StartTime++
		}
	}
	return stat, err
}

// exitingHerdrProofProc: the supervisor is alive at the proof's first read and
// gone at every later one.
type exitingHerdrProofProc struct {
	ProcFS
	hostReads int
}

func (proc *exitingHerdrProofProc) Stat(pid int) (ProcStat, error) {
	if pid == 20 {
		proc.hostReads++
		if proc.hostReads >= 2 {
			return ProcStat{}, fs.ErrNotExist
		}
	}
	return proc.ProcFS.Stat(pid)
}

func TestProveHerdrSeatClosure(t *testing.T) {
	t.Parallel()
	list := paneList(`{"pane_id":"w8:p4","workspace_id":"w8","tab_id":"w8:t1","terminal_id":"stable","focused":true}`)
	answer := `{"result":` + list + `}`
	for _, test := range []struct {
		name  string
		shell int
	}{
		{"shell-negative", -1}, {"shell-zero", 0}, {"shell-one", 1}, {"valid", 10}, {"socket-rebind", 10},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			server := herdrOwner(t, answer, "w8:p4", test.shell)
			seat := chatSeat("owner", server.socket, "w8:p4", "stable", 20)
			seat.SessionID, seat.Engine = "", ""
			db, _ := openState(t, seat)
			proc := hostProcs(map[int]string{20: "owner"})
			current := seat
			var got fleetdb.Seat
			var owned bool
			var err error
			if test.name == "socket-rebind" {
				current.HerdrSocket = herdrOwner(t, answer, "w8:p4", 10).socket
				current.HerdrPane, current.HerdrWorkspace = "w9:p2", "w9"
				must(t, db.UpdateSeat(ctx, seat, current))
				got, owned, err = proveHerdrSeatSnapshot(ctx, db, proc, seat, herdrListingFixture(t, list), false)
			} else {
				got, owned, err = ProveHerdrSeat(ctx, db, proc, seat)
			}
			if test.name == "valid" {
				if err != nil || !owned || got != seat {
					t.Fatalf("valid proof=%+v owned=%t err=%v", got, owned, err)
				}
				return
			}
			stored := storedSeat(t, db, seat.SeatID)
			if err == nil || owned || stored != current {
				t.Fatalf("unsafe %s proof=%+v owned=%t err=%v stored=%+v want=%+v",
					test.name, got, owned, err, stored, current)
			}
		})
	}
}

// procargs2 returns EINVAL for both foreign and vanished processes on Darwin.
// The independent kill and kinfo identity probes decide which evidence it is.
type unreadableSupervisorProc struct {
	*fakeProcFS
	probeErr, identityErr error
	uid                   uint32
}

func (p unreadableSupervisorProc) Cmdline(pid int) ([]string, error) {
	return nil, processReadError(pid, syscall.EINVAL, p.probeErr)
}

func (p unreadableSupervisorProc) ProcessIdentity(_ int) (ProcessIdentity, error) {
	return ProcessIdentity{EffectiveUID: p.uid}, p.identityErr
}

func TestHerdrSupervisorAbsenceDistinguishesDarwinUnreadability(t *testing.T) {
	t.Parallel()
	own := uint32(os.Geteuid())
	for _, tc := range []struct {
		name            string
		uid             uint32
		probe, identity error
		absent          bool
	}{
		{"foreign EINVAL", own + 1, syscall.EPERM, nil, true},
		{"same uid EINVAL", own, nil, nil, false},
		{"vanished EINVAL", own, syscall.ESRCH, nil, true},
		{"unknown identity", own + 1, syscall.EPERM, syscall.EIO, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proc := unreadableSupervisorProc{
				fakeProcFS:  &fakeProcFS{processes: map[int]fakeProcess{42: {}}},
				uid:         tc.uid,
				probeErr:    tc.probe,
				identityErr: tc.identity,
			}
			seat := fleetdb.Seat{SeatID: "restored", HerdrSocket: "fixture", HerdrPane: "w1:p1"}
			absent, err := HerdrSupervisorAbsent(proc, seat)
			if absent != tc.absent || (err == nil) != tc.absent {
				t.Fatalf("absence=%t err=%v want absence=%t", absent, err, tc.absent)
			}
		})
	}
}

// HerdrChatSeat finds the chat's seat by its supervisor in the caller's
// ancestry, whatever the inherited pane says; a legacy seat by the inherited
// pane and an ancestor's supervisor argv; an unreadable ancestor is an error.
func TestHerdrChatSeat(t *testing.T) {
	t.Parallel()
	proc := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(proc, name)
		must(t, os.MkdirAll(filepath.Dir(path), 0o700))
		must(t, os.WriteFile(path, []byte(body), 0o600))
	}
	write("20/cmdline", "pfm\x00internal\x00seat-host\x00legacy\x00")
	write("30/cmdline", "zsh\x00")
	write("20/stat", "20 (pfm) S 10 "+strings.Repeat("0 ", 17)+"9 0\n")
	must(t, os.MkdirAll(filepath.Join(proc, "50", "cmdline"), 0o700))
	seat := func(id, pane string, pid int, start uint64) fleetdb.Seat {
		s := herdrSeat(id, "/s", pane)
		s.State, s.SeatHostPID, s.SeatHostStart = "", pid, start
		return s
	}
	moved := seat("moved", "w9:p2", 20, 0)
	// stale sorts before born: an ended chat's seat whose supervisor pid the
	// live chat's supervisor (started at 9) reuses.
	stale := seat("a-stale", "w1:p1", 20, 5)
	born := seat("b-born", "w9:p2", 20, 9)
	legacy := seat("legacy", "w6:p3", 0, 0)
	for _, tc := range []struct {
		name, socket, env string
		seats             []fleetdb.Seat
		chain             []int
		want              string
		fails             bool
	}{
		{name: "supervisor ancestor", socket: "/s", env: "w6:p3", seats: []fleetdb.Seat{moved}, chain: []int{40, 20}, want: "moved"},
		{name: "other socket", socket: "/t", env: "w6:p3", seats: []fleetdb.Seat{moved}, chain: []int{40, 20}},
		{name: "no ancestor", socket: "/s", env: "w6:p3", seats: []fleetdb.Seat{moved}, chain: []int{40, 30}},
		{name: "legacy by env pane", socket: "/s", env: "w6:p3", seats: []fleetdb.Seat{legacy}, chain: []int{40, 20}, want: "legacy"},
		{name: "legacy other pane", socket: "/s", env: "w1:p1", seats: []fleetdb.Seat{legacy}, chain: []int{40, 20}},
		{name: "stale seat sharing the supervisor's reused pid", socket: "/s", env: "w6:p3", seats: []fleetdb.Seat{stale, born}, chain: []int{40, 20}, want: "b-born"},
		{name: "legacy unreadable", socket: "/s", env: "w6:p3", seats: []fleetdb.Seat{legacy}, chain: []int{50, 20}, fails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seat, found, err := HerdrChatSeat(tc.seats, NewProcFS(proc), tc.socket, tc.env, tc.chain)
			if tc.fails != (err != nil) || found != (tc.want != "") || seat.SeatID != tc.want {
				t.Fatalf("seat=%q found=%v err=%v, want %q fails=%v", seat.SeatID, found, err, tc.want, tc.fails)
			}
		})
	}
	pane, _, found, err := HerdrChatPane(context.Background(), nil, NewProcFS(proc), "/s", "w6:p3", []int{40})
	if err != nil || found || pane != "w6:p3" {
		t.Fatalf("no state: pane=%q found=%v err=%v, want the inherited pane", pane, found, err)
	}
}
