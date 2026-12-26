package chatrouter

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/place"
)

// A space is recorded for every chat and moves only one Herdr shows; the person's view goes with it only when it
// was on the chat.
func TestSpaceRecordsAndMovesOnlyAHerdrChat(t *testing.T) {
	me := func(terminal string) FakeAnswer {
		return status(map[string]any{"terminal": terminal, "directory": "/work/x"})
	}
	ok := FakeAnswer{JSON: map[string]any{}}
	herdr, tmux := me("herdr:/h.sock:term_1"), me("tmux:/run/cc-9:%0")
	const whoami = `whoami {"json":true}`
	const move = `space {"args":["glass"],"chat":"c1"}`
	for _, test := range []struct {
		name    string
		space   string
		shown   bool
		answers []FakeAnswer
		want    []string
		line    string
		wantErr string
		stored  string
	}{
		{
			name: "in Herdr", space: " glass ", answers: []FakeAnswer{herdr, ok}, want: []string{whoami, move}, stored: "glass",
			line: `chat is in space "glass", Herdr workspace "glass"`,
		},
		{
			name: "in Herdr, in view", space: "glass", shown: true, answers: []FakeAnswer{herdr, ok, ok}, stored: "glass",
			want: []string{whoami, move, `switch {"args":["c1"],"json":true}`},
			line: `chat is in space "glass", Herdr workspace "glass"; the view moved with it`,
		},
		{
			name: "in tmux", space: "glass", answers: []FakeAnswer{tmux}, want: []string{whoami}, stored: "glass",
			line: `chat space "glass" recorded: the chat is not in Herdr, so nothing moved; the picker files it under "glass"`,
		},
		{
			name: "cleared in tmux", answers: []FakeAnswer{tmux}, want: []string{whoami},
			line: "chat space cleared: the chat is not in Herdr, so nothing moved; the picker files it by its folder",
		},
		{
			name: "cleared in Herdr", answers: []FakeAnswer{herdr, ok}, want: []string{whoami, `space {"args":["x"],"chat":"c1"}`},
			line: `chat space cleared: the chat is back in its folder place, Herdr workspace "x"`,
		},
		{
			name: "Herdr refused", space: "glass", want: []string{whoami, move}, stored: "glass",
			answers: []FakeAnswer{herdr, {Exit: 1, Text: "crosschat: space: herdr is down", Failed: true}},
			wantErr: `space "glass" is recorded; Herdr did not move the chat: space: herdr is down`,
		},
		{
			name: "from no chat", space: "glass", want: []string{whoami},
			answers: []FakeAnswer{{Exit: 2, Text: "crosschat: in no chat", Failed: true}},
			wantErr: "identify the calling chat: in no chat",
		},
		{name: "two lines", space: "gl\nass", want: []string{}, wantErr: `the space name "gl\nass" must be one printable line`},
		{
			name: "home's own label", space: place.HomeLabel, want: []string{},
			wantErr: `the space name "` + place.HomeLabel + `" is home's place; pick another`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := bearing(t, test.answers...)
			rig.shown = test.shown
			line, err := rig.verbs.Space(context.Background(), test.space)
			state := fleetdb.OpenSharedState(context.Background(), rig.verbs.Runtime.Paths)
			spaces, readErr := state.Spaces(context.Background())
			if readErr = errors.Join(readErr, state.Close()); readErr != nil {
				t.Fatal(readErr)
			}
			if line != test.line || errText(err) != test.wantErr || spaces[claudeID].Space != test.stored ||
				!reflect.DeepEqual(rig.told(t), test.want) {
				t.Fatalf("Space = %q, %q, stored %q\ntold %q\nwant %q, %q, stored %q\ntold %q", line, errText(err),
					spaces[claudeID].Space, rig.told(t), test.line, test.wantErr, test.stored, test.want)
			}
		})
	}
}
