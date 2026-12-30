package chat

import (
	"context"
	"io"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// stepEndClock makes the end worker's pauses end at once for this test.
func stepEndClock(t *testing.T) {
	t.Helper()
	before := endClock
	endClock = newSteppedClock()
	t.Cleanup(func() { endClock = before })
}

// TestPendingEndOutlivesAClosingPane: a killed chat's supervisor is dead while Herdr still lists its pane
// for two looks. The end worker looks again and retires the seat, so no scan later calls it lost.
func TestPendingEndOutlivesAClosingPane(t *testing.T) {
	testjail.Fleet(t)
	stepEndClock(t)
	looks := 0
	socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
		if req.Method != "pane.list" {
			return nil, "unexpected_mutation"
		}
		looks++
		panes := []any{}
		if looks <= 2 {
			panes = append(panes, testjail.HerdrPaneInfo("w6:p3")["pane"])
		}
		return map[string]any{"type": "pane_list", "panes": panes}, ""
	})
	runtime, db, seat := nativeChatSeat(t, socket, "live")
	seat = nativeChatHost(t, db, seat, false)
	seat.EndPending = true
	if err := db.PutSeat(context.Background(), seat); err != nil {
		t.Fatal(err)
	}
	chat := headless.Chat{Backend: "herdr", SeatID: seat.SeatID, ID: seat.SessionID}
	if err := endHerdrSteps(context.Background(), chat, runtime.Paths, io.Discard); err != nil {
		t.Fatalf("the end gave up on a closing pane after %d looks: %v", looks, err)
	}
	if left, found, err := db.Seat(context.Background(), seat.SeatID); err != nil || found {
		t.Fatalf("ended seat still stored: %+v, %v", left, err)
	}
}
