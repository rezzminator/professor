package call

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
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

// herdrOpenCodeScreenCases judge the captured screens of a chat whose sidebar
// wraps its directory onto the rows of the message box.
func herdrOpenCodeScreenCases(t *testing.T) []herdrRawCase {
	t.Helper()
	const (
		menu = "ABORT: a menu, dialog or question is open in this OpenCode chat; nothing was typed and it was left open. " +
			"Whoever is at that window has to answer or close it; then call again"
		draft = "ABORT: an unsent draft is in this OpenCode chat's message box; nothing was typed and the draft was kept. " +
			"Call again once whoever is at that window has sent or cleared it"
		noBox = "ABORT: this OpenCode chat shows no message box (still starting, in shell mode, or showing a sub-agent); " +
			"nothing was typed. Call again in a few seconds, or look at its window: pfm chat capture"
	)
	idle, _ := openCodeScreen(t, "idle")
	tool, _ := openCodeScreen(t, "tool_running")
	palette, paletteStyled := openCodeScreen(t, "command_palette")
	idleStyled := func() string { _, styled := openCodeScreen(t, "idle"); return styled }()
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
	const answer = "word0 word1 word2"
	table := func(screen string) string { return strings.Replace(screen, answer, "Close       esc  ", 1) }
	cases := []herdrRawCase{
		{
			name: "opencode-idle-long-directory", body: "RUNTOOL now", before: idle, after: tool,
			wantPayload: "RUNTOOL now", wantTyped: true,
			wantMessage: `called LIVE into "w1:p2" — Herdr raw composer confirmed`,
		},
		{
			name: "opencode-key-table-in-answer", body: "RUNTOOL now", before: table(idle), styled: table(idleStyled),
			after: tool, wantPayload: "RUNTOOL now", wantTyped: true,
		},
		{name: "opencode-dialog", before: palette, styled: paletteStyled, wantMessage: menu},
		{name: "opencode-dialog-no-sidebar", before: narrow(palette), styled: narrow(paletteStyled), wantMessage: menu},
		{name: "opencode-permission", before: permission, wantMessage: menu},
		{name: "opencode-permission-under-quoted-prompt", before: "❯ \n" + permission, wantMessage: menu},
		{name: "opencode-starting", before: "\n", wantMessage: noBox},
	}
	for name, message := range map[string]string{
		"question": menu, "slash_menu": menu, "draft": draft, "shell_mode": noBox, "subagent_view": noBox,
	} {
		screen, styled := openCodeScreen(t, name)
		row := herdrRawCase{name: "opencode-" + name, before: screen, styled: styled, wantMessage: message}
		cases = append(cases, row)
	}
	// A dialog over rows that print the footer's words in the dialog's own colour.
	const dim = "\x1b[38;2;90;90;90m"
	lookalike := dim + "ctrl+p commands\x1b[0m\n  Commands  " + dim + "esc\x1b[0m\n" + strings.Replace(
		openCodeTestScreen(""), "ctrl+p commands",
		"\x1b[38;2;200;211;245mctrl+p \x1b[0m\x1b[38;2;130;139;184mcommands\x1b[0m", 1,
	)
	cases = append(cases, herdrRawCase{
		name: "opencode-dialog-under-footer-words", before: ansi.Strip(lookalike), styled: lookalike, wantMessage: menu,
	})
	cases = append(cases, herdrOpenCodeReceiptCases(t)...)
	for i := range cases {
		cases[i].id = pfmengine.OpenCode
		if !cases[i].wantTyped {
			cases[i].body, cases[i].wantCode = "R2", CodeUndelivered
		}
	}
	return cases
}

func herdrOpenCodeCases() []herdrRawCase {
	const hint = "Ask anything... \"Fix a TODO in the codebase\""
	const muted = "\x1b[38;2;130;139;184m"
	const foreground = "\x1b[38;2;200;211;245m"
	styled := strings.Replace(
		openCodeTestScreen(muted+hint+"\x1b[0m"),
		"ctrl+p commands",
		foreground+"ctrl+p \x1b[0m"+muted+"commands\x1b[0m",
		1,
	)
	return []herdrRawCase{
		{
			name:        "opencode-real-placeholder",
			id:          pfmengine.OpenCode,
			body:        "R2",
			before:      openCodeTestScreen(hint),
			styled:      styled,
			after:       "R2\n" + openCodeTestScreen(""),
			wantPayload: "R2",
			wantTyped:   true,
		},
		{
			name:     "opencode-real-draft",
			id:       pfmengine.OpenCode,
			body:     "R2",
			before:   openCodeTestScreen("private draft"),
			wantCode: CodeUndelivered,
		},
		{
			name: "opencode-literal-hint-draft", id: pfmengine.OpenCode, body: "R2", before: openCodeTestScreen(hint),
			styled: strings.Replace(styled, muted+hint, foreground+hint, 1), wantCode: CodeUndelivered,
		},
		{
			name:     "opencode-multiline-draft",
			id:       pfmengine.OpenCode,
			body:     "R2",
			before:   openCodeTestScreen("\n┃ private draft\n┃ "),
			wantCode: CodeUndelivered,
		},
	}
}
