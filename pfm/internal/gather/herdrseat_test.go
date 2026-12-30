package gather

import (
	"context"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// A native seat is found by its seat id, else its session or seat id, and only
// when it is a Herdr seat of the chat asked for.
func TestReadHerdrSeatFindsOnlyTheNativeSeatOfTheChat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, values := openState(t,
		fleetdb.Seat{SeatID: "native", SessionID: "s1", Engine: "cc", Backend: "herdr", State: "live"},
		fleetdb.Seat{SeatID: "moving", SessionID: "s3", Engine: "om", Backend: "herdr", State: "live"},
		fleetdb.Seat{SeatID: "tmux", SessionID: "s2", Engine: "cc", Backend: "tmux", State: "live"},
	)
	for _, tc := range []struct{ name, id, seatID, want string }{
		{"by session", "s1", "", "native"},
		{"by seat id as the chat", "native", "", "native"},
		{"by seat id", "s1", "native", "native"},
		{"seat of another chat", "s2", "native", ""},
		{"omp seat whose chat moved on, unrecorded", "s4", "moving", "moving"},
		{"omp seat by a session it does not record", "s4", "", ""},
		{"not a Herdr seat", "s2", "", ""},
		{"unknown", "ghost", "", ""},
		{"nothing asked", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			seat, found, err := ReadHerdrSeat(ctx, values, tc.id, tc.seatID)
			got := ""
			if found {
				got = seat.SeatID
			}
			if err != nil || got != tc.want {
				t.Fatalf("ReadHerdrSeat(%q, %q) = %q, %v; want %q", tc.id, tc.seatID, got, err, tc.want)
			}
		})
	}
}
