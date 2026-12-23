package hookentry

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// A Herdr alive but slower than the hook's deadline at the seat proof is no
// reporter error: a settle process proves the seat again and the report lands.
// A socket that takes no dial stays a reporter error, with nothing to re-send.
func TestHerdrNativeSeatStallIsSettledNotReported(t *testing.T) {
	for _, test := range []struct {
		name            string
		dead            bool
		errors, settles int
		named           string
	}{
		{name: "slow Herdr", settles: 1, named: "read response to pane.process_info"},
		{name: "dead socket", dead: true, errors: 1, named: "connect: no such file or directory"},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := newNativeActivityRig(t)
			var logged []string
			rig.deps.logError = func(_ string, _ time.Time, message string) error {
				logged = append(logged, message)
				return nil
			}
			if test.dead {
				darkenHerdr(t, rig.server)
			} else {
				rig.server.mu.Lock()
				rig.server.held = map[string]int{"pane.process_info": 1}
				rig.server.onHold = func() { rig.clock.Advance(herdrDeadline) }
				rig.server.mu.Unlock()
			}
			got := rig.event("prompt")
			settles := spawnedVerb(rig.spawned, herdrSettle)
			if got.rc != 0 || !strings.Contains(got.stderr, test.named) ||
				len(logged) != test.errors || len(settles) != test.settles {
				t.Fatalf("rc=%d stderr=%q errors=%q settles=%q, want %d errors, %d settles naming %q",
					got.rc, got.stderr, logged, settles, test.errors, test.settles, test.named)
			}
			if test.settles == 0 {
				return
			}
			runSpawned(t, settles, rig.deps)
			assertActivityReport(t, rig.server, "working", "")
			if len(logged) != 0 {
				t.Fatalf("errors after the settle = %q, want none", logged)
			}
		})
	}
}

// The replay of a stalled event leaves the seat as the event itself would have:
// bound to a compaction's new session, its lost note kept by a task notification
// and cleared by a prompt; once the seat moved to another chat it touches nothing.
func TestHerdrSettledSeatReplayKeepsTheSeat(t *testing.T) {
	const note = "the terminal was lost"
	for _, test := range []struct {
		name, step, moved     string
		wantSession, wantNote string
		reports               bool
	}{
		{name: "compaction", step: "compact", wantSession: "compacted-session", wantNote: note},
		{name: "task notification", step: "notified", wantSession: "activity-session", wantNote: note, reports: true},
		{name: "prompt", step: "prompt", wantSession: "activity-session", reports: true},
		{name: "another chat since", step: "end", moved: "newer-session", wantSession: "newer-session", wantNote: note},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := newNativeActivityRig(t)
			ctx := context.Background()
			db := fleetdb.OpenSharedState(ctx, paths.Values{StateDB: os.Getenv(paths.EnvStateDB)})
			t.Cleanup(func() { _ = db.Close() })
			seatNow := func() fleetdb.Seat {
				seats, err := db.Seats(ctx)
				if err != nil || len(seats) != 1 {
					t.Fatalf("seats = %+v err=%v, want the one native seat", seats, err)
				}
				return seats[0]
			}
			put := func(change func(*fleetdb.Seat)) {
				seat := seatNow()
				change(&seat)
				if err := db.PutSeat(ctx, seat); err != nil {
					t.Fatal(err)
				}
			}
			put(func(seat *fleetdb.Seat) { seat.LostNote = note })
			rig.server.mu.Lock()
			rig.server.held = map[string]int{"pane.process_info": 1}
			rig.server.onHold = func() { rig.clock.Advance(herdrDeadline) }
			if test.step == "compact" {
				rig.server.panes = nil // Claude in front: only one Herdr sees binds a start that changes no state
			}
			rig.server.mu.Unlock()
			got := rig.event(test.step)
			settles := spawnedVerb(rig.spawned, herdrSettle)
			if got.rc != 0 || len(settles) != 1 {
				t.Fatalf("rc=%d stderr=%q settles=%q, want one settle", got.rc, got.stderr, settles)
			}
			if test.moved != "" {
				put(func(seat *fleetdb.Seat) { seat.SessionID = test.moved })
			}
			before := len(rig.server.requests())
			runSpawned(t, settles, rig.deps)
			seat := seatNow()
			if seat.SessionID != test.wantSession || seat.LostNote != test.wantNote {
				t.Fatalf("seat session %q note %q, want %q %q",
					seat.SessionID, seat.LostNote, test.wantSession, test.wantNote)
			}
			if test.reports {
				assertActivityReport(t, rig.server, "working", "")
			} else if test.moved != "" && len(rig.server.requests()) != before {
				t.Fatalf("a superseded replay reached Herdr: %q", rig.server.requests()[before:])
			}
		})
	}
}
