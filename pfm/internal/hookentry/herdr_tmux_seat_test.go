package hookentry

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestHerdrTmuxSeatLifecycle(t *testing.T) {
	root := t.TempDir()
	values := paths.Values{StateDB: filepath.Join(root, "pfm.db")}
	db := fleetdb.OpenSharedState(context.Background(), values)
	defer func() { _ = db.Close() }()
	seat := fleetdb.Seat{SeatID: "cc-native-test", SessionID: "old", Engine: "cc", Backend: "tmux", State: "live"}
	if err := db.PutSeat(context.Background(), seat); err != nil {
		t.Fatal(err)
	}
	reporter := herdrReporter{
		options: herdrOptions{engine: "cc", event: herdr.EventStart},
		deps: herdrDeps{seatPaths: &values, getenv: func(key string) string {
			if key == "TMUX" {
				return filepath.Join(root, seat.SeatID) + ",12,0"
			}
			return ""
		}},
	}
	if err := reporter.tmuxSeatLifecycle(context.Background(), herdrPayload{SessionID: "bound"}); err != nil {
		t.Fatal(err)
	}
	got, found, err := db.Seat(context.Background(), seat.SeatID)
	if err != nil || !found || got.SessionID != "bound" {
		t.Fatalf("tmux binding=%+v found=%v err=%v", got, found, err)
	}
	// The chat's own exit ends it: the seat goes.
	reporter.options.event, reporter.tmuxPane = herdr.EventEnd, "%0"
	exit := herdrPayload{SessionID: "bound", Reason: "prompt_input_exit"}
	if err := reporter.tmuxSeatLifecycle(context.Background(), exit); err != nil {
		t.Fatal(err)
	}
	if _, found, err := db.Seat(context.Background(), seat.SeatID); err != nil || found {
		t.Fatalf("tmux seat after the chat's exit found=%v err=%v, want it deleted",
			found, err)
	}
}
