package call

import (
	"context"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// Rows a projected OpenCode screen ends with in place of a composer row when
// its message box takes no text: a menu, dialog or question holds the keys, or
// no box is on screen.
const (
	openCodeMenuRow  = "(OpenCode: menu open)"
	openCodeNoBoxRow = "(OpenCode: no message box)"
)

var (
	// openCodeDialogTitle is the title row of an OpenCode dialog, drawn over the
	// transcript while the message box below still looks empty and ready.
	openCodeDialogTitle = lazyregexp.MustCompile(`(?m)\S {2,}(esc)(?:/enter)?(?: {2,}|$)`)
	// openCodeSubagentBar is what a sub-agent's session shows in the box's place.
	openCodeSubagentBar = lazyregexp.MustCompile(`┃ .*\(\d+ of \d+\) {2,}Parent `)
	// openCodeMarker is a prompt marker a transcript row opens with: quoted text,
	// never OpenCode's own composer.
	openCodeMarker = lazyregexp.MustCompile(`(?m)^((?:\s|\x1b\[[0-9;]*m)*)[❯›]`)
)

// herdrRawCapture projects OpenCode's box onto the shared composer guard.
// The footer stays for the busy check; transcript rows are cut at the box's
// right edge, so a sidebar beside them is not read as transcript.
func herdrRawCapture(ctx context.Context, target Target, format string) (string, error) {
	screen, _, err := herdrCaptureFormat(ctx, target, herdrRecentLines, format)
	if err != nil || target.Engine != string(pfmengine.OpenCode) {
		return screen, err
	}
	styled := screen
	if format == "" && openCodeDialogTitle.MatchString(ansi.Strip(screen)) {
		// Only its colours tell a dialog from transcript text of the same shape.
		if styled, _, err = herdrCaptureFormat(ctx, target, herdrRecentLines, "ansi"); err != nil {
			return "", err
		}
	}
	return openCodeComposer(screen, openCodeDialogOpen(styled)), nil
}

// openCodeComposer reads the message box of OpenCode 1.14.30 to 1.18.18:
// contiguous left-border rows, a model row, and a bottom border whose width is
// the box's. Past 120 columns a sidebar shares those rows, its directory beside
// the box, so only the border's columns are read, of the transcript too. An
// unreadable box is never an empty one.
func openCodeComposer(screen string, dialog bool) string {
	lines := strings.Split(openCodeMarker.ReplaceAllString(screen, "$1 "), "\n")
	without := func(row string) string { return strings.Join(lines, "\n") + "\n" + row }
	end, left, right := openCodeBorderRow(lines), 0, 0
	if end >= 0 {
		row := ansi.Strip(lines[end])
		border := strings.TrimLeft(row, " ")
		left = ansi.StringWidth(row) - ansi.StringWidth(border)
		right = left + ansi.StringWidth(strings.Fields(border)[0])
	}
	if end < 0 {
		// A permission prompt or a question stands in the box's place, bordered
		// down to the last row.
		foot := ansi.Strip(lastNonEmptyLines(screen, 2))
		if strings.HasPrefix(strings.TrimSpace(foot), "┃") && !openCodeSubagentBar.MatchString(foot) {
			return without(openCodeMenuRow)
		}
		return without(openCodeNoBoxRow)
	}
	if dialog {
		return without(openCodeMenuRow)
	}
	start := end
	var box []string // top to bottom, borders cut off
	for ; start > 0; start-- {
		text, bordered := strings.CutPrefix(ansi.Strip(ansi.Cut(lines[start-1], left, right)), "┃")
		if !bordered {
			break
		}
		if strings.HasSuffix(strings.TrimRight(text, " "), "┃") {
			return without(openCodeMenuRow) // a completion popup, bordered on both sides
		}
		box = append([]string{ansi.Cut(lines[start-1], left+1, right)}, box...)
	}
	if len(box) < 4 || !strings.Contains(ansi.Strip(box[len(box)-1]), " · ") {
		return without(openCodeNoBoxRow)
	}
	var body []string
	for _, text := range box[:len(box)-1] {
		if strings.TrimSpace(ansi.Strip(text)) != "" {
			body = append(body, text)
		}
	}
	draft := strings.Join(body, " ")
	plain := strings.TrimSpace(ansi.Strip(draft))
	// Hints use textMuted, not SGR dim. Compare to the commands hint in
	// this capture, never a hardcoded theme colour. A typed lookalike uses
	// the foreground; indistinguishable themes fail closed.
	if len(body) == 1 && strings.HasPrefix(plain, "Ask anything...") {
		foreground, muted := openCodeFooterColors(lines[end+1:])
		if muted != "" && foreground != "" && muted != foreground && openCodeWordColor(draft, plain) == muted {
			draft = "\x1b[2m" + plain + "\x1b[0m"
		}
	}
	transcript := lines[:start]
	for i := range transcript {
		transcript[i] = ansi.Cut(transcript[i], 0, right)
	}
	return strings.Join(transcript, "\n") + "\n" + strings.Join(lines[end:], "\n") + "\n❯ " + draft
}

// openCodeBorderRow is the index of the message box's bottom border, the last
// one in lines, or -1 when no box is on screen.
func openCodeBorderRow(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.HasPrefix(strings.TrimLeft(ansi.Strip(lines[i]), " "), "╹▀") {
			return i
		}
	}
	return -1
}

// openCodeFooterColors are the text and muted colours OpenCode paints its
// "ctrl+p commands" hint with.
func openCodeFooterColors(footer []string) (foreground, muted string) {
	row := strings.Join(footer, "\n")
	return openCodeWordColor(row, "ctrl+p"), openCodeWordColor(row, "commands")
}

// openCodeDialogOpen reports a dialog on a styled screen. OpenCode dims all
// behind a dialog, the footer too, so the title row's "esc" wears neither
// footer colour; in the transcript it wears one. Unreadable colours are a dialog.
func openCodeDialogOpen(styled string) bool {
	lines := strings.Split(styled, "\n")
	// The colours are the footer's alone: a transcript or dialog row may print
	// the same words in the dialog's colour.
	var foreground, muted string
	if end := openCodeBorderRow(lines); end >= 0 {
		foreground, muted = openCodeFooterColors(lines[end+1:])
	}
	for _, line := range lines {
		row := ansi.Strip(line)
		for _, match := range openCodeDialogTitle.FindAllStringSubmatchIndex(row, -1) {
			at := ansi.StringWidth(row[:match[2]])
			color := openCodeWordColor(ansi.Cut(line, at, at+len("esc")), "esc")
			if color == "" || color != foreground && color != muted {
				return true
			}
		}
	}
	return false
}

// openCodeRefusal says why a projected screen takes no message, and what the
// caller can do about it.
func openCodeRefusal(screen string) string {
	switch lastNonEmptyLines(screen, 1) {
	case openCodeMenuRow:
		return "ABORT: a menu, dialog or question is open in this OpenCode chat; nothing was typed and it was left open. " +
			"Whoever is at that window has to answer or close it; then call again"
	case openCodeNoBoxRow:
		return "ABORT: this OpenCode chat shows no message box (still starting, in shell mode, or showing a sub-agent); " +
			"nothing was typed. Call again in a few seconds, or look at its window: pfm chat capture"
	default:
		return "ABORT: an unsent draft is in this OpenCode chat's message box; nothing was typed and the draft was kept. " +
			"Call again once whoever is at that window has sent or cleared it"
	}
}

// Read only the explicitly rendered foreground of every nonspace rune in
// word. Unsupported or mixed styling is not evidence of a placeholder.
func openCodeWordColor(styled, word string) string {
	var text strings.Builder
	var colors []string
	color := ""
	for styled != "" {
		match := ansiPattern.FindStringIndex(styled)
		end := len(styled)
		if match != nil {
			end = match[0]
		}
		for _, r := range styled[:end] {
			text.WriteRune(r)
			for range len(string(r)) {
				colors = append(colors, color)
			}
		}
		if match == nil {
			break
		}
		sequence := styled[match[0]:match[1]]
		switch {
		case sequence == "\x1b[0m", sequence == "\x1b[m", sequence == "\x1b[39m":
			color = ""
		case strings.HasPrefix(sequence, "\x1b[38;") && strings.HasSuffix(sequence, "m"):
			color = sequence
		case strings.HasPrefix(sequence, "\x1b[48;") && strings.HasSuffix(sequence, "m"):
			// Background-only changes preserve foreground.
		default:
			color = ""
		}
		styled = styled[match[1]:]
	}
	start := strings.Index(text.String(), word)
	if start < 0 {
		return ""
	}
	want := ""
	for i, r := range word {
		if unicode.IsSpace(r) {
			continue
		}
		got := colors[start+i]
		if got == "" || (want != "" && got != want) {
			return ""
		}
		want = got
	}
	return want
}
