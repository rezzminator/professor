package chatrouter

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chat"
)

// A person is told the pane Herdr shows a chat in; one Herdr cannot place keeps its terminal's own id.
func TestSeatNamesTheHerdrPane(t *testing.T) {
	for _, test := range []struct {
		name, terminal string
		panes          map[string]HerdrPane
		err            error
		want           chat.CallTarget
		warning        string
	}{
		{
			name: "shown", terminal: "herdr:/h.sock:t7", panes: map[string]HerdrPane{"t7": {ID: "w1:p2"}},
			want: chat.CallTarget{Backend: "herdr", SocketPath: "/h.sock", Pane: "w1:p2"},
		},
		{
			name: "not shown", terminal: "herdr:/h.sock:t7",
			want: chat.CallTarget{Backend: "herdr", SocketPath: "/h.sock", Pane: "t7"},
		},
		{
			name: "Herdr is gone", terminal: "herdr:/h.sock:t7", err: errors.New("no server"),
			want:    chat.CallTarget{Backend: "herdr", SocketPath: "/h.sock", Pane: "t7"},
			warning: "pfm: name the Herdr pane of t7: no server\n",
		},
		{
			name: "tmux", terminal: "tmux:/run/cc-1:%0", panes: map[string]HerdrPane{"%0": {ID: "w1:p2"}},
			want: chat.CallTarget{Backend: "tmux", SocketPath: "/run/cc-1", Pane: "%0"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var warnings bytes.Buffer
			verbs := Verbs{
				HerdrPanes: func(context.Context, string) (map[string]HerdrPane, error) { return test.panes, test.err },
			}
			verbs.Warnings = &warnings
			if got := verbs.seat(t.Context(), test.terminal); got != test.want || warnings.String() != test.warning {
				t.Fatalf("seat = %+v, warned %q; want %+v, %q", got, warnings.String(), test.want, test.warning)
			}
		})
	}
}
