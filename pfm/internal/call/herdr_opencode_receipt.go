package call

import (
	"context"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// openCodeQueuedBadge is the row under a message OpenCode holds for the
// running turn.
var openCodeQueuedBadge = lazyregexp.MustCompile(`^\s*┃\s+QUEUED(?:\s|$)`)

// openCodeText is the text of transcript rows, their ┃ borders dropped, so a
// message reads the same over several rows as in one.
func openCodeText(rows string) string {
	return normalizeSpace(strings.ReplaceAll(ansi.Strip(rows), "┃", " "))
}

// openCodeProbes are the two ends of a sent message, one of which a transcript
// still shows when the message is taller than the window.
func openCodeProbes(sent, body string) []string {
	probes := []string{headRunes(normalizeSpace(sent), 24)}
	if body = normalizeSpace(body); len([]rune(body)) > 24 {
		probes = append(probes, tailRunes(body, 24))
	}
	return probes
}

// openCodeLanded reports whether after's transcript gained the message of
// probes: it holds one more often than before's, or, where the same message
// sent earlier scrolled off, an idle chat's text below the last one changed.
func openCodeLanded(before, after string, probes []string, idle bool) bool {
	// The border and footer below it redraw on their own, so they are no evidence.
	transcript := func(screen string) string {
		lines := strings.Split(withoutLastComposerLine(screen), "\n")
		if end := openCodeBorderRow(lines); end >= 0 {
			lines = lines[:end]
		}
		return openCodeText(strings.Join(lines, "\n"))
	}
	was, is := transcript(before), transcript(after)
	below := func(text, probe string) string { return text[strings.LastIndex(text, probe)+len(probe):] }
	return slices.ContainsFunc(probes, func(probe string) bool {
		count := strings.Count(is, probe)
		return count > strings.Count(was, probe) || idle && count > 0 && below(is, probe) != below(was, probe)
	})
}

// awaitOpenCodeLanded re-reads the window until the message lands: OpenCode
// empties the composer a moment before it draws the message. It presses nothing,
// and returns the last screen it read.
func (engine *Engine) awaitOpenCodeLanded(
	ctx context.Context, target Target, before, after string, probes []string, idle bool,
) (string, bool, error) {
	for range engine.options.EnterTries {
		if openCodeLanded(before, after, probes, idle) {
			return after, true, nil
		}
		engine.sleepContext(ctx, engine.options.EnterSettle)
		var err error
		if after, err = herdrRawCapture(ctx, target, ""); err != nil {
			return after, false, err
		}
	}
	return after, openCodeLanded(before, after, probes, idle), nil
}

// openCodeQueued reports whether the screen shows the message of probes as
// QUEUED: held for the running turn, not yet read by the model.
func openCodeQueued(screen string, probes []string) bool {
	badge := false
	lines := strings.Split(withoutLastComposerLine(screen), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		badge = badge || openCodeQueuedBadge.MatchString(ansi.Strip(lines[i]))
		rest := openCodeText(strings.Join(lines[i:], "\n"))
		if slices.ContainsFunc(probes, func(probe string) bool { return strings.Contains(rest, probe) }) {
			return badge
		}
	}
	return false
}
