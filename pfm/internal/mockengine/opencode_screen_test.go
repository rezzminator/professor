package mockengine

import (
	"strings"
	"testing"
)

func TestOpenCodeFrame(t *testing.T) {
	const (
		border = "  ╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n"
		foot   = "  ┃\n  ┃  Build · MODEL\n" + border
		idle   = "   tab agents  ctrl+p commands\n"
	)
	for _, test := range []struct {
		name            string
		history, queued []string
		draft, busy     string
		menu            *Step
		left            bool
		want            string
	}{
		{name: "empty box", want: "  ┃\n  ┃\n" + foot + idle},
		{name: "draft", draft: "half a thought", want: "  ┃\n  ┃  half a thought\n" + foot + idle},
		{
			name:    "a prompt and its answer, the prompt wider than the box",
			history: []string{"> " + strings.Repeat("word ", 15) + "end", "⏺ pong"},
			want: "  ┃\n  ┃  word word word word word word word word word word word word word word\n  ┃  word end\n  ┃\n\n" +
				"⏺ pong\n\n  ┃\n  ┃\n" + foot + idle,
		},
		{
			name: "a prompt held for the running turn", history: []string{"> one"}, queued: []string{"two"},
			busy: "esc interrupt",
			want: "  ┃\n  ┃  one\n  ┃\n\n  ┃\n  ┃  two\n  ┃   QUEUED\n  ┃\n\n  ┃\n  ┃\n" + foot +
				"   esc interrupt  tab agents  ctrl+p commands\n",
		},
		{
			name: "a menu in the box's place", menu: &Step{Type: StepMenu, Options: []string{"Yes"}},
			want: "\n  1. Yes\nEnter to confirm · Esc to cancel\n",
		},
		{name: "ended", history: []string{"⏺ pong"}, left: true, want: "⏺ pong\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			screen := &pane{
				glyph: "MODEL", openCode: true, history: test.history, queued: test.queued,
				footer: test.busy, menu: test.menu, left: test.left,
			}
			for _, r := range test.draft {
				screen.draft.apply(keyEvent{kind: keyRune, r: r})
			}
			want := "\x1b[2J\x1b[H" + strings.ReplaceAll(test.want, "\n", "\r\n")
			if got := screen.render(); got != want {
				t.Fatalf("frame:\n%s\nwant:\n%s\n%q", got, want, got)
			}
		})
	}
}
