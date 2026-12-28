package chatrouter

import (
	"context"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

func TestChatsWordsALostChatsEnd(t *testing.T) {
	verbs, _ := over(t, acting(t), FakeAnswer{JSON: map[string]any{"chats": []any{
		map[string]any{"name": "lost", "state": "ended", "end_reason": "lost", "killed_at": 1},
		map[string]any{"name": "exited", "state": "ended", "end_reason": "exit", "killed_at": 1},
	}}})
	listed, err := verbs.Chats(context.Background(), ChatsRequest{Killed: true})
	if err != nil || len(listed.Rows) != 2 || listed.Rows[0].LostNote != "restart loss unknown" ||
		listed.Rows[1].LostNote != "" {
		t.Fatalf("Chats = %+v, %v; want the lost chat alone noted", listed.Rows, err)
	}
}

// A chat that ended while its Herdr seat stands was lost with its pane: it is listed on ask beside the running
// ones, the ended chats of no seat left out, and a chat somebody ended too.
func TestChatsListsTheChatsLostWithTheirPane(t *testing.T) {
	running := map[string]any{"name": "here", "session_id": "s1", "state": "idle", "terminal": "herdr:/h.sock:t1"}
	verbs, _ := over(t, acting(t),
		FakeAnswer{JSON: map[string]any{"chats": []any{running}}},
		FakeAnswer{JSON: map[string]any{"killed_count": 3, "chats": []any{
			running,
			map[string]any{"name": "gone", "session_id": "s2", "state": "ended", "terminal": "herdr:/h.sock:t2"},
			map[string]any{"name": "left", "session_id": "s3", "state": "ended"},
			map[string]any{"name": "stopped", "session_id": "s4", "state": "ended", "end_reason": "ended"},
			map[string]any{"name": "restarted", "session_id": "s5", "state": "ended", "end_reason": "ended"},
		}}})
	verbs.Seats = func(context.Context) ([]fleetdb.Seat, error) {
		return []fleetdb.Seat{
			{SessionID: "s1", Backend: "herdr", HerdrSocket: "/h.sock", State: "live"},
			{SessionID: "s2", Backend: "herdr", HerdrSocket: "/h.sock", State: "lost", LostNote: "pane gone"},
			{SessionID: "s4", Backend: "herdr", HerdrSocket: "/h.sock", State: "lost", LostNote: "ended by pfm"},
			{SessionID: "s5", Backend: "herdr", HerdrSocket: "/h.sock", State: "lost", LostNote: chat.RestartNote},
		}, nil
	}
	listed, err := verbs.Chats(t.Context(), ChatsRequest{Lost: true})
	if err != nil || len(listed.Rows) != 3 || listed.Rows[0].Name != "here" || listed.KilledCount != 3 ||
		listed.Rows[2].Name != "restarted" {
		t.Fatalf(
			"Chats = %+v, %v; want the running chat, the lost one, the one a restart ended and 3 killed",
			listed,
			err,
		)
	}
	if row := listed.Rows[1]; row.Name != "gone" || row.State != "dead" ||
		row.Presence != "HERDR LOST /h.sock: pane gone" {
		t.Errorf("the lost chat = %+v", row)
	}
}
