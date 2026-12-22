package chatrouter

import (
	"context"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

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

// A name crosschat made up is marked as none, so a program reads no name for the chat.
func TestChatsMarksAMadeUpName(t *testing.T) {
	verbs, _ := over(t, acting(t), FakeAnswer{JSON: map[string]any{"chats": []any{
		map[string]any{"name": "app-1a2b", "state": "idle", "unnamed": true},
		map[string]any{"name": "builder", "state": "idle"},
	}}})
	listed, err := verbs.Chats(context.Background(), ChatsRequest{})
	if err != nil || len(listed.Rows) != 2 {
		t.Fatalf("Chats = %+v, %v; want two rows", listed.Rows, err)
	}
	if got := [2]bool{listed.Rows[0].Nameless, listed.Rows[1].Nameless}; got != [2]bool{true, false} {
		t.Errorf("Nameless = %v, want [true false]", got)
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
