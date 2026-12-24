package mockengine

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/rezzminator/professor/pfm/internal/gather"
)

// openCodeWidth is the columns of the fake OpenCode's transcript and message
// box, narrower than any pane the suites open.
const openCodeWidth = 76

// openCodeFrame is the screen in the shapes OpenCode 1.18.18 draws and
// internal/call/herdr_opencode.go reads: every prompt a block behind a left
// border, the message box over its model row and bottom border, and the busy
// line in the footer under it. An empty box carries no hint text.
func (screen *pane) openCodeFrame() string {
	var out strings.Builder
	out.WriteString("\x1b[2J\x1b[H")
	bordered := func(rows string) {
		for row := range strings.SplitSeq(rows, "\n") {
			out.WriteString(strings.TrimRight("  ┃  "+row, " ") + "\r\n")
		}
	}
	wrapped := func(text string) string { return ansi.Wrap(text, openCodeWidth-6, "") }
	for _, line := range screen.history {
		if prompt, sent := strings.CutPrefix(line, "> "); sent {
			bordered("\n" + wrapped(prompt) + "\n")
		} else {
			out.WriteString(strings.ReplaceAll(wrapped(line), "\n", "\r\n") + "\r\n")
		}
		out.WriteString("\r\n")
	}
	for _, line := range screen.queued {
		bordered("\n" + wrapped(line) + "\n QUEUED\n")
		out.WriteString("\r\n")
	}
	bordered("\n" + wrapped(screen.draft.text()) + "\n\nBuild · " + screen.glyph)
	out.WriteString("  ╹" + strings.Repeat("▀", openCodeWidth-3) + "\r\n")
	busy := ""
	if screen.footer != "" {
		busy = screen.footer + "  "
	}
	out.WriteString("   " + busy + "tab agents  ctrl+p commands\r\n")
	return out.String()
}

// paintTitle writes the terminal title: OpenCode's bare name until the session
// has a title of its own.
func (session *openCodeSession) paintTitle() error {
	title := gather.OpenCodePaneTitlePrefix + session.title
	if gather.OpenCodeUntitled(session.title) {
		title = gather.OpenCodeUntitledPane
	}
	if _, err := fmt.Fprintf(session.proc.stdout, "\x1b]0;%s\a", title); err != nil {
		return fmt.Errorf("paint opencode title: %w", err)
	}
	return nil
}
