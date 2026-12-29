package call

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// openCodeTestScreen is a small OpenCode message box holding draft, as drawn
// in an offline Herdr terminal.
func openCodeTestScreen(draft string) string {
	border := "╹" + strings.Repeat("▀", 60)
	return "┃\n┃  " + draft + "\n┃\n┃  Build · Fixture Model\n" + border + "\n  tab agents  ctrl+p commands"
}

// openCodeScreen is one screen of testdata/opencode, captured from OpenCode
// 1.18.18 in a private Herdr terminal and cut to its lower rows: styled as
// Herdr's ANSI read answers it, plain as its text read does.
func openCodeScreen(t *testing.T, name string) (plain, styled string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", "opencode", name+".ansi"))
	if err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(ansi.Strip(string(body)), "\n")
	for i := range rows {
		rows[i] = strings.TrimRight(rows[i], " ")
	}
	return strings.Join(rows, "\n"), string(body)
}

// TestOpenCodeComposer: what each captured OpenCode screen projects for the
// shared composer guard: an empty box, a draft, a dialog holding the keys, or
// no box at all.
func TestOpenCodeComposer(t *testing.T) {
	const (
		hint       = "Ask anything... \"Fix a TODO in the codebase\""
		muted      = "\x1b[38;2;130;139;184m"
		foreground = "\x1b[38;2;200;211;245m"
		empty      = "empty"
		draft      = "draft"
		menu       = "menu"
		noBox      = "no box"
	)
	placeholder := strings.Replace(
		openCodeTestScreen(muted+hint+"\x1b[0m"),
		"ctrl+p commands",
		foreground+"ctrl+p \x1b[0m"+muted+"commands\x1b[0m",
		1,
	)
	idle, idleStyled := openCodeScreen(t, "idle")
	palette, paletteStyled := openCodeScreen(t, "command_palette")
	permission, _ := openCodeScreen(t, "permission")
	// The same dialog in a pane too narrow for the sidebar: its rows end the line.
	narrow := func(screen string) string {
		rows := strings.Split(screen, "\n")
		for i := range rows {
			rows[i] = strings.TrimRight(ansi.Cut(rows[i], 0, 131), " ")
		}
		return strings.Join(rows, "\n")
	}
	// An answer that prints a key table: "esc" ends a row as a dialog's title does.
	table := func(screen string) string {
		return strings.Replace(screen, "word0 word1 word2", "Close       esc  ", 1)
	}
	// A dialog over rows that print the footer's words in the dialog's own colour.
	const dim = "\x1b[38;2;90;90;90m"
	lookalike := dim + "ctrl+p commands\x1b[0m\n  Commands  " + dim + "esc\x1b[0m\n" + strings.Replace(
		openCodeTestScreen(""), "ctrl+p commands",
		"\x1b[38;2;200;211;245mctrl+p \x1b[0m\x1b[38;2;130;139;184mcommands\x1b[0m", 1,
	)
	type row struct{ name, screen, styled, want string }
	cases := []row{
		{name: "idle", screen: idle, styled: idleStyled, want: empty},
		{name: "a key table in an answer", screen: table(idle), styled: table(idleStyled), want: empty},
		{name: "dialog", screen: palette, styled: paletteStyled, want: menu},
		{name: "dialog, no sidebar", screen: narrow(palette), styled: narrow(paletteStyled), want: menu},
		{name: "permission", screen: permission, want: menu},
		{name: "permission under a quoted prompt", screen: "❯ \n" + permission, want: menu},
		{name: "dialog under the footer's words", screen: ansi.Strip(lookalike), styled: lookalike, want: menu},
		{name: "starting", screen: "\n", want: noBox},
		{name: "real placeholder", screen: placeholder, styled: placeholder, want: empty},
		{name: "typed draft", screen: openCodeTestScreen("private draft"), want: draft},
		{
			name:   "a draft spelling the hint",
			screen: strings.Replace(placeholder, muted+hint, foreground+hint, 1), want: draft,
		},
		{name: "multiline draft", screen: openCodeTestScreen("\n┃ private draft\n┃ "), want: draft},
	}
	for name, want := range map[string]string{
		"question": menu, "slash_menu": menu, "draft": draft, "shell_mode": noBox, "subagent_view": noBox,
	} {
		screen, styled := openCodeScreen(t, name)
		cases = append(cases, row{name: name, screen: screen, styled: styled, want: want})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			styled := cmp.Or(tc.styled, tc.screen)
			got := openCodeComposer(tc.screen, openCodeDialogOpen(styled))
			lines := strings.Split(got, "\n")
			state := draft
			switch lines[len(lines)-1] {
			case openCodeMenuRow:
				state = menu
			case openCodeNoBoxRow:
				state = noBox
			default:
				isEmpty, _, err := ComposerEmpty(got, func() (string, error) { return got, nil })
				if err != nil {
					t.Fatal(err)
				}
				if isEmpty {
					state = empty
				}
			}
			if state != tc.want {
				t.Fatalf("composer = %s, want %s: %q", state, tc.want, got)
			}
		})
	}
}
