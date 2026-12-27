package chat

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// TestEndForRestartKeepsTheSeat: the end intent stands while the chat is ended, then the seat stays, lost, with
// the recipe that opens it again; an end that fails leaves the seat live.
func TestEndForRestartKeepsTheSeat(t *testing.T) {
	refused := errors.New("refused")
	for _, test := range []struct {
		name        string
		end         error
		state, note string
	}{
		{"ended", nil, stateLost, RestartNote},
		{"refused", refused, liveState, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			testjail.Fleet(t)
			ctx := context.Background()
			now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			testwait.ProcessClock(t, clock.NewFake(now))
			runtime, db, seat := nativeChatSeat(t, "/h.sock", liveState)
			seat = nativeChatHost(t, db, seat, false)
			chat := headless.Chat{Backend: "herdr", SeatID: seat.SeatID, ID: seat.SessionID}
			err := EndForRestart(ctx, chat, runtime.Paths, func(ctx context.Context) error {
				if during, _, err := db.Seat(ctx, seat.SeatID); err != nil || !during.EndPending ||
					during.UpdatedAt != now.Unix() {
					t.Errorf(
						"seat while its chat ends = %+v, %v; want its end pending since %d",
						during,
						err,
						now.Unix(),
					)
				}
				return test.end
			})
			if !errors.Is(err, test.end) {
				t.Fatalf("EndForRestart = %v, want %v", err, test.end)
			}
			after, found, err := db.Seat(ctx, seat.SeatID)
			if err != nil || !found || after.EndPending || after.State != test.state || after.LostNote != test.note {
				t.Fatalf("seat = %+v, %v, %v; want state %q note %q", after, found, err, test.state, test.note)
			}
			if _, err := db.ReadSeatRun(seat.SeatID); err != nil {
				t.Fatalf("its launch recipe: %v", err)
			}
		})
	}
}
