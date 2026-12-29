package gather

import (
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// A seat whose Herdr socket file is gone (Herdr restarted under it) retires
// once its supervisor, never stamped, runs nowhere (a stamped one is
// TestProvedListingRetiresDeadSeatOnly's stopped-dead); a socket that
// refuses keeps a dead stamped supervisor's own note; a socket that refuses
// an unstamped seat, a supervisor that runs, an unreadable process table, a
// read-only listing and an end in flight leave the durable row as it is.
func TestProvedListingRetiresSeatOfVanishedSocket(t *testing.T) {
	t.Parallel()
	supervised := &fakeProcFS{processes: map[int]fakeProcess{50: supervisor("legacy", 1)}}
	for _, tc := range []struct {
		name     string
		refused  bool
		stamped  bool
		unbound  bool // a reservation that never named a pane
		readOnly bool
		pending  bool
		proc     ProcFS
		wantNote string // "" leaves the stored row unchanged
		wantDead bool
	}{
		{name: "never stamped, no supervisor anywhere", proc: noSupervisor(), wantNote: "gone", wantDead: true},
		{
			name: "stamped supervisor dead, socket refuses", refused: true, stamped: true, proc: noSupervisor(),
			wantNote: retireLostNote, wantDead: true,
		},
		{name: "never stamped, never named a pane", unbound: true, proc: noSupervisor(), wantNote: failedBirthNote},
		{name: "never stamped, socket refuses", refused: true, proc: noSupervisor()},
		{name: "never stamped, supervisor runs", proc: supervised},
		{name: "process table unreadable", proc: pidsUnreadableProc{noSupervisor()}},
		{name: "read-only listing", readOnly: true, proc: noSupervisor(), wantDead: true},
		{name: "end in flight", pending: true, proc: noSupervisor(), wantDead: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			socket := filepath.Join(testjail.ShortRoot(t), "herdr-api.sock")
			if tc.refused {
				listener, err := net.Listen("unix", socket)
				must(t, err)
				listener.(*net.UnixListener).SetUnlinkOnClose(false)
				must(t, listener.Close())
			}
			seat := chatSeat("legacy", socket, "w1:p9", "", 0)
			seat.EndPending, seat.UpdatedAt = tc.pending, time.Now().Unix()
			if tc.unbound {
				seat.HerdrPane, seat.HerdrWorkspace = "", ""
			}
			if tc.stamped {
				seat.SeatHostPID, seat.SeatHostStart = 30, 9
			}
			db, _ := openState(t, seat)
			rows := listSeats(db, tc.proc, tc.readOnly, seat)
			gone := "Herdr socket " + socket + " is gone and the seat's supervisor with it"
			wantNote := tc.wantNote
			if wantNote == "gone" {
				wantNote = "retired by pfm scan: " + gone + "; resume recipe retained"
			}
			if tc.unbound {
				stored := storedSeat(t, db, seat.SeatID)
				if len(rows) != 0 || stored.State != "failed" || stored.LostNote != wantNote {
					t.Fatalf("rows=%+v stored %+v, want no row and failed with %q", rows, stored, wantNote)
				}
				return
			}
			if len(rows) != 1 || rows[0].Err == nil {
				t.Fatalf("rows=%+v, want one row with its error", rows)
			}
			gotErr := rows[0].Err.Error()
			switch {
			case tc.wantDead && !tc.refused:
				if want := "HERDR DEAD legacy: " + gone; gotErr != want || rows[0].Seat.State != "lost" {
					t.Fatalf("row state %q err %q, want lost and %q", rows[0].Seat.State, gotErr, want)
				}
			case tc.wantDead:
				if want := "HERDR DEAD legacy: saved supervisor exited"; gotErr != want {
					t.Fatalf("row err %q, want %q", gotErr, want)
				}
			default:
				if want := "HERDR UNREACHABLE " + socket + ": "; !strings.HasPrefix(gotErr, want) ||
					rows[0].Seat.State != "live" {
					t.Fatalf("row state %q err %q, want live and the prefix %q", rows[0].Seat.State, gotErr, want)
				}
			}
			stored := storedSeat(t, db, seat.SeatID)
			if wantNote == "" {
				if stored != seat {
					t.Fatalf("stored %+v, want unchanged %+v", stored, seat)
				}
				return
			}
			if stored.State != "lost" || stored.LostNote != wantNote {
				t.Fatalf("stored state %q note %q, want lost and %q", stored.State, stored.LostNote, wantNote)
			}
		})
	}
}
