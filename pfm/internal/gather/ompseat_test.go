package gather

import (
	"context"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// A live omp seat follows its chat to the session its terminal's note, or the file it holds, names, and a listing
// that may write records it; a seat whose session cannot be told keeps the recorded one.
func TestOMPSeatFollowsItsChatAfterNew(t *testing.T) {
	for _, test := range []struct {
		name  string
		argv  []string
		held  bool
		noted time.Duration // the note's age after the omp began, 0 for none
		want  string
	}{
		{name: "noted", argv: []string{"omp", "--session-id", ompOne}, noted: time.Second, want: ompTwo},
		{name: "held", argv: []string{"omp", "--session-id", ompOne}, held: true, want: ompTwo},
		{name: "an earlier omp's note", argv: []string{"omp"}, noted: -time.Hour, want: ompOne},
		{name: "its arguments alone", argv: []string{"omp", "--session-id", ompTwo}, want: ompOne},
		{name: "no chat on screen", argv: []string{"omp", "config"}, noted: time.Second, want: ompOne},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, root := context.Background(), t.TempDir()
			moved := ompFile(root, "-orchard", ompTwo)
			links := []FDLink{{FD: 0, Target: "/dev/ttys009"}}
			if test.held {
				links = append(links, FDLink{FD: 20, Target: moved})
			}
			if test.noted != 0 {
				noteOMPTerminal(t, root, moved, test.noted)
			}
			seat := chatSeat("seat", "/run/herdr.sock", "w1:p1", "term", 50)
			seat.Engine, seat.SessionID, seat.Name = "om", ompOne, "the first"
			db, _ := openState(t, seat)
			must(t, db.SetSpace(ctx, ompOne, "glass", 1))
			proc := &fakeProcFS{processes: map[int]fakeProcess{
				50: supervisor("seat", 1),
				51: {cmdline: test.argv, stat: ProcStat{ParentPID: 50}, fdLinks: links, birth: ompBirth},
				52: {
					cmdline: []string{"omp", "a tool's own"},
					stat:    ProcStat{ParentPID: 51},
					fdLinks: links,
					birth:   ompBirth,
				},
			}}
			row := HerdrSeat{Seat: seat}
			for _, err := range moveOMPSeats(ctx, proc, []string{root}, map[int]*HerdrSeat{50: &row},
				func(seat fleetdb.Seat, session string) (fleetdb.Seat, error) {
					return MoveSeatSession(ctx, db, seat, session)
				}) {
				t.Error(err)
			}
			if stored := storedSeat(t, db, "seat"); row.Seat.SessionID != test.want || stored.SessionID != test.want {
				t.Errorf("listed %s, recorded %s; want %s", row.Seat.SessionID, stored.SessionID, test.want)
			}
			if stored, kept := storedSeat(
				t,
				db,
				"seat",
			), test.want == ompOne; (stored.Name != "") != kept ||
				row.Seat.Name != stored.Name {
				t.Errorf("the seat of %s is named %q, listed %q", test.want, stored.Name, row.Seat.Name)
			}
			spaces, err := db.Spaces(ctx)
			must(t, err)
			if spaces[test.want].Space != "glass" {
				t.Errorf("spaces = %v, want the chat's own to follow it to %s", spaces, test.want)
			}
		})
	}
}
