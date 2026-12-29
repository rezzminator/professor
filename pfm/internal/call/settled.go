package call

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// paneBusyTailLines is how much of that history the busy test sees. busy is a
// LIVE property of the footer at the bottom of the pane; an "esc to interrupt"
// retained in scrollback from a turn that ended long ago would read as busy
// forever, so the busy test keeps its visible-footer scope while the receipt
// count gets the history.
const paneBusyTailLines = 20

// IsFooterBusy is the busy test for a whole pane capture: IsBusyFor scoped to
// the pane's last paneBusyTailLines non-empty lines, where the live spinner and
// footer render. A whole-screen test reads the chat's own transcript prose — an
// answer saying "read 27,615 tokens" still on screen — as a turn that never
// ends. Inside that window a Claude transcript RECORD line is dropped too: an
// agent's `● Agent "X" finished · 46s` or a `⏺ Read 27,615 tokens` matches
// busyPattern's `· \d+s` / `\d+ tokens` arms and, sitting under an idle
// composer, kept the pane "busy" until new output scrolled it away — a
// chained waiter could miss the turn boundary (2026-09-25). For Claude,
// IsBusyFor itself reads only the engine's spinner row and interrupt hint, so
// the continuation lines of a final answer cannot hold the pane busy either.
func IsFooterBusy(engine pfmengine.ID, capture string) bool {
	tail := lastNonEmptyLines(capture, paneBusyTailLines)
	if engine != pfmengine.OpenCode {
		tail = withoutRecordLines(tail)
	}
	return IsBusyFor(engine, tail)
}

// withoutRecordLines drops every line whose first non-space rune is a Claude
// transcript record bullet (● or ⏺). The live spinner never opens with one —
// its glyphs are ✻ ✢ ✶ ✳ ✽ · — so the busy arms still see it.
func withoutRecordLines(tail string) string {
	lines := strings.Split(tail, "\n")
	kept := lines[:0]
	for _, line := range lines {
		trimmed := strings.TrimLeftFunc(ansi.Strip(line), unicode.IsSpace)
		if strings.HasPrefix(trimmed, "●") || strings.HasPrefix(trimmed, "⏺") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}
