package chatrouter

import (
	"context"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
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

// Every ended chat is listed on ask alone, without the terminal it left.
func TestChatsListsEndedChatsOnAsk(t *testing.T) {
	answer := FakeAnswer{JSON: map[string]any{"chats": []any{
		map[string]any{"name": "gone", "state": "ended", "end_reason": "exit", "terminal": "tmux:/run/cc-1:%0"},
	}}}
	verbs, fake := over(t, acting(t), answer, answer)
	defer func() { // the whole record is asked for only where ended chats are listed
		want := []string{`ls {"json":true}`, `ls {"all":true,"json":true,"uncapped":true}`}
		if got := asked(t, fake); !slices.Equal(got, want) {
			t.Errorf("asked %q, want %q", got, want)
		}
	}()
	for _, ended := range []bool{false, true} {
		listed, err := verbs.Chats(context.Background(), ChatsRequest{Ended: ended})
		if err != nil || (len(listed.Rows) == 1) != ended {
			t.Fatalf("Chats with ended %v = %+v, %v", ended, listed.Rows, err)
		}
		if ended && listed.Rows[0].Seat != (chat.CallTarget{}) {
			t.Errorf("an ended chat names the terminal %+v, want none", listed.Rows[0].Seat)
		}
	}
}

// A chat in Herdr is found by the pane Herdr shows it in, as by the terminal crosschat records.
func TestInTerminalTakesHerdrsPane(t *testing.T) {
	answer := FakeAnswer{JSON: map[string]any{"chats": []any{
		map[string]any{"name": "a", "state": "idle", "terminal": "herdr:/h.sock:t7"},
		map[string]any{"name": "b", "state": "idle", "terminal": "herdr:/h.sock:t8"},
	}}}
	for _, pane := range []string{"w1:p2", "t7"} {
		verbs, _ := over(t, acting(t), answer)
		verbs.HerdrPanes = func(context.Context, string) (map[string]HerdrPane, error) {
			return map[string]HerdrPane{"t7": {ID: "w1:p2"}, "t8": {ID: "w1:p3"}}, nil
		}
		server, err := verbs.connect(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		rows, err := verbs.inTerminal(t.Context(), server, "/h.sock", pane)
		if err != nil || len(rows) != 1 || rows[0].Name != "a" {
			t.Errorf("chats in pane %s = %+v, %v; want a alone", pane, rows, err)
		}
	}
}

// A tmux server that stopped between crosschat's answer and the pane read is an ended chat, listed only
// where ended chats are; any other tmux failure still warns and keeps the row.
func TestChatsTakesAStoppedTmuxServerAsAnEndedChat(t *testing.T) {
	for _, test := range []struct {
		name, stderr   string
		ended          bool
		rows, warnings []string
	}{
		{name: "no server running", stderr: "no server running on /run/cc-1\n"},
		{
			name: "socket gone, listing ended chats", ended: true,
			stderr: "error connecting to /run/cc-1 (No such file or directory)\n",
			rows:   []string{"a dead session= pane="},
		},
		{
			name: "server left mid-answer, listing ended chats", ended: true,
			stderr: "server exited unexpectedly\n", rows: []string{"a dead session= pane="},
		},
		{
			name: "any other failure", stderr: "error connecting to /run/cc-1 (Permission denied)\n",
			rows:     []string{"a idle session=cc-1 pane=%0"},
			warnings: []string{"read the tmux session of a: list the panes of /run/cc-1: exit status 1"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			verbs, _ := over(t, acting(t), FakeAnswer{JSON: map[string]any{"chats": []any{
				map[string]any{"name": "a", "state": "idle", "terminal": "tmux:/run/cc-1:%0"},
			}}})
			verbs.Panes = tmuxPanes
			ctx := pfmtmux.WithClientRunner(t.Context(),
				testjail.TmuxRunner(deps.RunResult{ExitCode: 1, Stderr: []byte(test.stderr)}))
			listed, err := verbs.Chats(ctx, ChatsRequest{Ended: test.ended})
			var rows []string
			for index := range listed.Rows {
				row := &listed.Rows[index]
				rows = append(rows, row.Name+" "+row.State+" session="+row.Session+" pane="+row.Seat.Pane)
			}
			if err != nil || !slices.Equal(rows, test.rows) || !slices.Equal(listed.Warnings, test.warnings) {
				t.Fatalf("Chats = %q, warnings %q, %v; want %q, %q",
					rows, listed.Warnings, err, test.rows, test.warnings)
			}
		})
	}
}
