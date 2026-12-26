package call

// This file is the one answer to "has this chat's input come up yet": a
// booting TUI swallows whatever reaches it before its composer is live, so
// internal/spawn's submit proof waits for the composer row.

// ComposerHoldReads is how many consecutive captures must show a composer
// row before the input counts as live: one read can catch a splash frame that
// paints the glyph before the TUI takes keys, and Codex paints its composer
// FIRST and its startup overlays a beat later.
const ComposerHoldReads = 4

// ComposerRowShown reports whether a capture draws a composer row at all —
// the line LastComposerLine finds. A screen without one cannot take a message.
func ComposerRowShown(capture string) bool {
	return composerLastLine(capture) != ""
}
