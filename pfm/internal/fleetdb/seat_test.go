package fleetdb

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestSeatSchema(t *testing.T) {
	wantColumns(t, openTestStore(t), "seat",
		"seat_id", "session_id", "engine", "backend", "tmux_socket", "tmux_pane", "herdr_socket", "herdr_pane",
		"herdr_workspace", "name", "state", "reload_pending", "lost_note", "updated_at", "herdr_terminal_id",
		"seat_host_pid", "seat_host_start", "seat_host_birth", "end_pending",
	)
}

// herdrSeat is a live Herdr seat at pane, the base most seat cases change.
func herdrSeat(id, pane string) Seat {
	return Seat{SeatID: id, Backend: "herdr", State: "live", HerdrSocket: "/fixture/herdr.sock", HerdrPane: pane}
}

func putSeats(t *testing.T, state *Store, seats ...Seat) {
	t.Helper()
	for index := range seats {
		must(t, state.PutSeat(context.Background(), seats[index]))
	}
}

func wantSeat(t *testing.T, label string, want Seat) func(Seat, bool, error) {
	t.Helper()
	return func(got Seat, found bool, err error) {
		t.Helper()
		if err != nil || !found || got != want {
			t.Fatalf("%s = %+v, found=%v, %v; want %+v", label, got, found, err, want)
		}
	}
}

func wantNoSeat(t *testing.T, state *Store, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if got, found, err := state.Seat(context.Background(), id); err != nil || found {
			t.Fatalf("Seat(%s) = %+v, found=%v, %v; want none", id, got, found, err)
		}
	}
}

func TestSeatCRUD(t *testing.T) {
	state := openTestStore(t)
	ctx := context.Background()
	seat := herdrSeat("seat-1", "w6:p3")
	seat.SessionID, seat.Engine = "6fafd8a7-5059-4288-bf58-23e60c5fdb88", "cc"
	seat.HerdrWorkspace, seat.Name, seat.UpdatedAt = "w6", "REVIEW", 123
	putSeats(t, state, seat)
	wantSeat(t, "Seat()", seat)(state.Seat(ctx, seat.SeatID))
	wantSeat(t, "SeatBySession()", seat)(state.SeatBySession(ctx, seat.SessionID))
	wantSeat(t, "SeatByPane()", seat)(state.SeatByPane(ctx, seat.HerdrSocket, seat.HerdrPane))
	seat.Name = "INTEGRATION"
	putSeats(t, state, seat)
	expect(t, "Seats()", []Seat{seat})(state.Seats(ctx))
	for _, bad := range []Seat{
		{SeatID: "bad-backend", Backend: "other", State: "live"},
		{SeatID: "bad-state", Backend: "herdr", State: "other"},
		{Backend: "herdr", State: "live"},
	} {
		if err := state.PutSeat(ctx, bad); err == nil {
			t.Fatalf("PutSeat(%+v) accepted invalid seat", bad)
		}
	}
	// A Herdr fork's lineage is keyed by its seat: the seat's end takes it, another fork's stays.
	for _, id := range []string{seat.SeatID, "other-fork"} {
		must(t, state.RecordBranchSeat(ctx, id, "parent-id", 123))
	}
	must(t, state.DeleteSeat(ctx, seat.SeatID))
	wantNoSeat(t, state, seat.SeatID)
	expect(t, "branch seats after the seat's delete", map[string]BranchSeat{
		"other-fork": {Socket: "other-fork", Parent: "parent-id", CreatedAt: 123},
	})(state.BranchSeats(ctx))
	must(t, state.Close())
	if err := state.PutSeat(ctx, seat); err == nil {
		t.Fatal("write on closed database succeeded")
	}
	if _, _, err := state.Seat(ctx, seat.SeatID); err == nil {
		t.Fatal("read on closed database became absence")
	}
}

func TestPutSeatRetiresTmuxRowsForMovedSessionOnlyAfterInsert(t *testing.T) {
	state := openTestStore(t)
	ctx := context.Background()
	tmux := func(id, session string, at int64) Seat {
		return Seat{SeatID: id, SessionID: session, Backend: "tmux", State: "live", UpdatedAt: at}
	}
	herdr := func(id, session, pane string) Seat {
		seat := herdrSeat(id, pane)
		seat.SessionID, seat.UpdatedAt = session, 200
		return seat
	}
	putSeats(t, state, tmux("cc-old", "S1", 100), tmux("cc-other", "S2", 0), herdr("herdr-owner", "S3", "w1:p1"),
		tmux("cc-refused", "S4", 100), herdr("new-herdr", "S1", "w1:p2"))
	wantNoSeat(t, state, "cc-old")
	for _, id := range []string{"cc-other", "herdr-owner", "new-herdr"} {
		if _, found, err := state.Seat(ctx, id); err != nil || !found {
			t.Fatalf("seat %s found=%v err=%v, want it kept", id, found, err)
		}
	}
	if err := state.PutSeat(ctx, herdr("refused-herdr", "S4", "w1:p1")); err == nil {
		t.Fatal("duplicate live Herdr pane was accepted")
	}
	wantSeat(t, "row prior to a refused insert", tmux("cc-refused", "S4", 100))(state.Seat(ctx, "cc-refused"))
	putSeats(t, state, tmux("cc-replacement", "S4", 101))
	wantNoSeat(t, state, "cc-refused")
}

func TestSeatByPaneOwner(t *testing.T) {
	ctx := context.Background()
	t.Run("a failed owner is ignored", func(t *testing.T) {
		state := openTestStore(t)
		failed := herdrSeat("failed", "w1:p1")
		failed.State, failed.UpdatedAt = "failed", 100
		live := herdrSeat("live", "w1:p1")
		putSeats(t, state, failed, live)
		wantSeat(t, "SeatByPane()", live)(state.SeatByPane(ctx, live.HerdrSocket, live.HerdrPane))
	})
	t.Run("historical duplicates are refused", func(t *testing.T) {
		state := openTestStore(t)
		owner := herdrSeat("first", "w6:p3")
		putSeats(t, state, owner)
		// Model an already-duplicated database, bypassing the mutation API.
		run(t, state, "INSERT INTO seat ("+seatColumns+") SELECT 'second',"+
			strings.TrimPrefix(seatColumns, "seat_id,")+" FROM seat WHERE seat_id='first'")
		got, found, err := state.SeatByPane(ctx, owner.HerdrSocket, owner.HerdrPane)
		want := "herdr pane w6:p3 at /fixture/herdr.sock has multiple live seats"
		if errorText(err) != want || found || got.SeatID != "" {
			t.Fatalf("ambiguous owner = %+v, found=%v, %v; want %q", got, found, err, want)
		}
	})
}

func TestSeatUpdateRejectsStaleCanonicalAddress(t *testing.T) {
	state := openTestStore(t)
	ctx := context.Background()
	before := herdrSeat("moving", "w1:p1")
	putSeats(t, state, before)
	moved, stale := before, before
	moved.HerdrPane, stale.HerdrPane = "w2:p4", "w3:p9"
	must(t, state.UpdateSeat(ctx, before, moved))
	if err := state.UpdateSeat(ctx, before, stale); err == nil {
		t.Fatal("stale canonical writer overwrote moved seat")
	}
	wantSeat(t, "canonical seat", moved)(state.Seat(ctx, before.SeatID))
}

// A testjail home's shared state is served from memory through the marker the
// SQLite door leaves at its path, so a reader that stats the path first finds
// the seat, and a second spelling of the directory (macOS reaches its temp
// directory through /private) reaches the same database.
func TestReadSeatsFindsTheSeatTheDoorServesFromMemory(t *testing.T) {
	testjail.Fleet(t)
	values, err := paths.Resolve()
	must(t, err)
	ctx := context.Background()
	state := openState(t, values.StateDB)
	putSeats(t, state, Seat{
		SeatID: "seat-memory", SessionID: "session-memory", Engine: "claude",
		Backend: "tmux", TmuxSocket: "tmux-fixture", TmuxPane: "%1", State: "live",
	})
	rows, err := ReadSeats(ctx, values)
	if err != nil || len(rows) != 1 || rows[0].SeatID != "seat-memory" {
		t.Fatalf("ReadSeats(%s) = %+v, %v; want the one seat seat-memory", values.StateDB, rows, err)
	}
	link := filepath.Join(t.TempDir(), "link")
	must(t, os.Symlink(filepath.Dir(values.StateDB), link))
	linked, err := sqlitedb.OpenStore(ctx, filepath.Join(link, "pfm.db"))
	must(t, err)
	t.Cleanup(func() { _ = linked.Close() })
	for query, want := range map[string]string{"SELECT seat_id FROM seat": "seat-memory", "PRAGMA journal_mode": "memory"} {
		var got string
		if err := linked.QueryRowContext(ctx, query).Scan(&got); err != nil || got != want {
			t.Fatalf("%s through %s = %q, %v; want %s", query, link, got, err, want)
		}
	}
}

// The reader must work before any writer has added ownership columns.
func TestReadSeatsPreOwnershipV6(t *testing.T) {
	for _, added := range []string{"", "ALTER TABLE seat ADD COLUMN herdr_terminal_id TEXT NOT NULL DEFAULT '';"} {
		t.Run(fmt.Sprintf("partial=%t", added != ""), func(t *testing.T) {
			values := paths.Values{StateDB: filepath.Join(t.TempDir(), "legacy.db")}
			seedSharedState(
				t,
				values.StateDB,
				migrationV6+migrationV7+added+fmt.Sprintf("PRAGMA user_version=%d;", SchemaVersion)+`
INSERT INTO seat(seat_id,session_id,engine,backend,tmux_socket,tmux_pane,herdr_socket,herdr_pane,herdr_workspace,name,state,reload_pending,lost_note,updated_at)
VALUES('legacy','session','claude','herdr','','','fixture.sock','w1:p2','w1','OLD','live',0,'',42);`,
			)
			before, err := os.ReadFile(values.StateDB)
			must(t, err)
			rows, err := ReadSeats(context.Background(), values)
			want := []Seat{
				{
					SeatID: "legacy", SessionID: "session", Engine: "claude", Backend: "herdr", State: "live",
					HerdrSocket: "fixture.sock", HerdrPane: "w1:p2", HerdrWorkspace: "w1", Name: "OLD", UpdatedAt: 42,
				},
			}
			expect(t, "pre-ownership read", want)(rows, err)
			store := OpenSharedStateReadOnly(context.Background(), values)
			defer func() { _ = store.Close() }()
			ctx := context.Background()
			expect(t, "read-only Store seats", want)(store.Seats(ctx))
			wantSeat(t, "read-only Seat()", want[0])(store.Seat(ctx, "legacy"))
			wantSeat(t, "read-only SeatBySession()", want[0])(store.SeatBySession(ctx, "session"))
			wantSeat(t, "read-only SeatByPane()", want[0])(store.SeatByPane(ctx, "fixture.sock", "w1:p2"))
			after, err := os.ReadFile(values.StateDB)
			must(t, err)
			if !bytes.Equal(before, after) {
				t.Fatal("read-only enumeration wrote the old-schema database")
			}
		})
	}
}

func TestSeatFailurePublicationRejectsChangedBinding(t *testing.T) {
	for name, change := range map[string]func(*Seat){
		"host":     func(s *Seat) { s.SeatHostPID++ },
		"terminal": func(s *Seat) { s.HerdrTerminalID = "replacement" },
		"end":      func(s *Seat) { s.EndPending = true },
	} {
		t.Run(name, func(t *testing.T) {
			state := openTestStore(t)
			ctx := context.Background()
			before := herdrSeat("failure", "w1:p1")
			before.SessionID, before.HerdrTerminalID = "conversation", "terminal"
			before.SeatHostPID, before.SeatHostStart, before.SeatHostBirth = 10, 20, 30
			putSeats(t, state, before)
			next, failed := before, before
			change(&next)
			must(t, state.UpdateSeat(ctx, before, next))
			failed.State, failed.LostNote = "failed", "old attempt"
			if err := state.UpdateSeat(ctx, before, failed); err == nil {
				t.Fatal("stale failure publication overwrote changed binding")
			}
			wantSeat(t, "binding", next)(state.Seat(ctx, before.SeatID))
		})
	}
}

func TestSeatLifecycleIgnoresHeartbeatConflict(t *testing.T) {
	for name, lifecycle := range map[string]struct{ state, note string }{
		"start": {"live", "started"}, "failure": {"failed", "exec failed"}, "heartbeat": {"live", ""},
	} {
		t.Run(name, func(t *testing.T) {
			state := openTestStore(t)
			ctx := context.Background()
			before := Seat{SeatID: "heartbeat", Backend: "herdr", State: "live", SessionID: "session", UpdatedAt: 1}
			putSeats(t, state, before)
			concurrent, after := before, before
			concurrent.UpdatedAt, concurrent.Name = 4, "renamed"
			must(t, state.UpdateSeat(ctx, before, concurrent))
			after.UpdatedAt, after.State, after.LostNote = 3, lifecycle.state, lifecycle.note
			must(t, state.UpdateSeat(ctx, before, after))
			want := concurrent
			want.State, want.LostNote = lifecycle.state, lifecycle.note
			wantSeat(t, "composed lifecycle", want)(state.Seat(ctx, before.SeatID))
		})
	}
}

func TestSeatLifecycleComposesLearnedSession(t *testing.T) {
	for name, lifecycle := range map[string]struct{ state, note string }{
		"retry-start": {"live", ""}, "failure": {"failed", "exec failed"},
	} {
		t.Run(name, func(t *testing.T) {
			state := openTestStore(t)
			ctx := context.Background()
			before := herdrSeat("learning", "w1:p1")
			before.State, before.LostNote, before.SessionID, before.Engine = "failed", "retry", "provisional", "cc"
			before.HerdrTerminalID, before.SeatHostPID, before.SeatHostStart = "terminal", 10, 20
			putSeats(t, state, before)
			learned, after := before, before
			learned.SessionID = "engine-session"
			must(t, state.UpdateSeat(ctx, before, learned))
			after.State, after.LostNote = lifecycle.state, lifecycle.note
			must(t, state.UpdateSeat(ctx, before, after))
			after.SessionID = learned.SessionID
			wantSeat(t, "started authority", after)(state.Seat(ctx, before.SeatID))
		})
	}
}
