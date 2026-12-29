package picker

import (
	"context"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/ui"
)

func TestPickerKillAndDeactivate(t *testing.T) {
	seat := chatrouter.FakeAnswer{JSON: map[string]any{"chat_id": "c1", "session_id": liveID, "state": "idle"}}
	outcome := func(name string) chatrouter.FakeAnswer {
		return chatrouter.FakeAnswer{JSON: map[string]any{"outcome": name}}
	}
	unknown := chatrouter.FakeAnswer{Exit: 4, Text: "crosschat: no chat", Failed: true}
	kill := ui.KillChange{ID: liveID, Killed: true}
	unkill := ui.KillChange{ID: liveID}
	for _, test := range []struct {
		name    string
		changes []ui.KillChange // applied in turn; wantErr is the last one's
		answers map[string]chatrouter.FakeAnswer
		want    []string
		killed  bool // the ledger holds the chat afterwards
		wantErr string
	}{
		{
			name: "a stored chat", changes: []ui.KillChange{kill}, killed: true,
			answers: map[string]chatrouter.FakeAnswer{"resolve": seat, "kill": outcome("hidden")},
			want:    []string{`resolve {"args":["` + liveID + `"]}`, `kill {"args":["` + liveID + `"],"now":true}`},
		},
		{
			name: "a chat crosschat does not know", changes: []ui.KillChange{kill}, killed: true,
			answers: map[string]chatrouter.FakeAnswer{"resolve": unknown},
			want:    []string{`resolve {"args":["` + liveID + `"]}`},
		},
		{
			name: "a live row whose pane is unknown is stopped by its id", killed: true,
			changes: []ui.KillChange{{ID: liveID, Killed: true, Live: true, Socket: "cc-1"}},
			answers: map[string]chatrouter.FakeAnswer{"resolve": seat, "kill": outcome("hidden")},
			want:    []string{`resolve {"args":["` + liveID + `"]}`, `kill {"args":["` + liveID + `"],"now":true}`},
		},
		{
			name: "a live row crosschat does not know is hidden and still running", killed: true,
			changes: []ui.KillChange{{ID: liveID, Killed: true, Live: true, Socket: "cc-1"}},
			answers: map[string]chatrouter.FakeAnswer{"resolve": unknown},
			want:    []string{`resolve {"args":["` + liveID + `"]}`},
			wantErr: liveID + " is hidden but still running: crosschat does not know it",
		},
		{
			name: "unkill of a chat nobody knows and nothing killed", changes: []ui.KillChange{unkill},
			answers: map[string]chatrouter.FakeAnswer{"resolve": unknown},
			want:    []string{`resolve {"args":["` + liveID + `"]}`},
			wantErr: liveID + " is not killed; nothing was unkilled",
		},
		{
			name: "unkill lifts pfm's ledger too", changes: []ui.KillChange{kill, unkill},
			answers: map[string]chatrouter.FakeAnswer{
				"resolve": seat, "kill": outcome("hidden"), "unkill": outcome("unhidden"),
			},
			want: []string{
				`resolve {"args":["` + liveID + `"]}`, `kill {"args":["` + liveID + `"],"now":true}`,
				`resolve {"args":["` + liveID + `"]}`, `unkill {"args":["` + liveID + `"]}`,
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime, told := crosschatFake(t, test.answers)
			apply := killApplier(context.Background(), runtime)
			var err error
			for _, change := range test.changes {
				err = apply(change)
			}
			got := ""
			if err != nil {
				got = err.Error()
			}
			database, openErr := store.Open()
			if openErr != nil {
				t.Fatal(openErr)
			}
			defer func() {
				if err := database.Close(); err != nil {
					t.Error(err)
				}
			}()
			_, killed, readErr := database.Killed(context.Background(), liveID)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if got != test.wantErr || killed != test.killed || !reflect.DeepEqual(told(), test.want) {
				t.Fatalf("error %q, killed %t, told %q\nwant %q, %t, %q",
					got, killed, told(), test.wantErr, test.killed, test.want)
			}
		})
	}
	t.Run("deactivate ends the chat", func(t *testing.T) {
		runtime, told := crosschatFake(t, map[string]chatrouter.FakeAnswer{"resolve": seat, "end": outcome("ended")})
		apply := deactivateApplier(context.Background(), runtime)
		if err := apply(compose.Row{Kind: compose.LiveClaude, ID: liveID, Socket: "cc-1", PaneID: "%0"}); err != nil {
			t.Fatal(err)
		}
		want := []string{`resolve {"args":["` + liveID + `"]}`, `end {"args":["` + liveID + `"]}`}
		if got := told(); !reflect.DeepEqual(got, want) {
			t.Fatalf("told %q, want %q", got, want)
		}
		if err := apply(compose.Row{Kind: compose.LiveClaude, ID: liveID}); err == nil ||
			err.Error() != "selected chat has no live server" {
			t.Fatalf("a row with no server = %v", err)
		}
	})
}

// A refresh pass asks crosschat once for states, once for schedules, and marks the rows by what it read.
