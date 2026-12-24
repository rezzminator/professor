package gather

import (
	"strings"
	"time"
	"unicode/utf16"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// OpenCodePaneTitlePrefix is what OpenCode's own terminal-title escape puts in
// front of a session title, which tmux's automatic-rename then copies into the
// pane title ("OC | P:OPENCODE"). No pfm code writes it — it is read here and
// nowhere else.
const OpenCodePaneTitlePrefix = "OC | "

// OpenCodeUntitledPane is the whole terminal title OpenCode writes on its home
// screen and in a session it has not titled yet.
var OpenCodeUntitledPane = pfmengine.MustLookup(pfmengine.OpenCode).Name

// openCodeUntitledPrefix opens the title OpenCode's store holds for a session
// it has not titled yet: "New session - {ISO time}".
const openCodeUntitledPrefix = "New session - "

// OpenCodeUntitled reports whether a stored session title is empty or
// OpenCode's own placeholder, which names no chat.
func OpenCodeUntitled(title string) bool {
	_, err := time.Parse(time.RFC3339Nano, strings.TrimPrefix(title, openCodeUntitledPrefix))
	return title == "" || strings.HasPrefix(title, openCodeUntitledPrefix) && err == nil
}

// OpenCodePaneName is the session name a live OpenCode pane title carries:
// the title minus OpenCode's own "OC | " prefix.
//
// The prefix is the whole test. A pane whose TUI has not written its title
// escape yet still wears whatever the terminal put there — on a real host that
// is the MACHINE HOSTNAME — and that string names the box, not the chat.
// Returning it whole named a running chat after the machine and let the title
// rung below claim a session for a hostname that merely matched its title.
// No prefix, no name: the caller falls back to the seat's socket.
func OpenCodePaneName(title string) string {
	if !strings.HasPrefix(title, OpenCodePaneTitlePrefix) {
		return ""
	}
	return strings.TrimPrefix(title, OpenCodePaneTitlePrefix)
}

// OpenCodePaneShows reports whether name, a pane title's OpenCodePaneName, is
// how OpenCode shows the session title: whole, or, past 40 UTF-16 units, its
// first 37 and "..." (a pair the cut splits arrives as a replacement rune).
func OpenCodePaneShows(name, title string) bool {
	if name == "" {
		return false
	}
	if name == title {
		return true
	}
	head, cut := strings.CutSuffix(name, "...")
	units := utf16.Encode([]rune(title))
	return cut && len(units) > 40 &&
		strings.TrimRight(head, "\uFFFD") == strings.TrimRight(string(utf16.Decode(units[:37])), "\uFFFD")
}
