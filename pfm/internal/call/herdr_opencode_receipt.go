package call

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// openCodeQueuedBadge is the row under a message OpenCode holds for the
// running turn.
var openCodeQueuedBadge = lazyregexp.MustCompile(`^\s*┃\s+QUEUED(?:\s|$)`)

// openCodeText is the text of transcript rows, their ┃ borders blanked, so a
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
	was, is := openCodeText(openCodeTranscript(before)), openCodeText(openCodeTranscript(after))
	below := func(text, probe string) string { return text[strings.LastIndex(text, probe)+len(probe):] }
	return slices.ContainsFunc(probes, func(probe string) bool {
		count := strings.Count(is, probe)
		return count > strings.Count(was, probe) || idle && count > 0 && below(is, probe) != below(was, probe)
	})
}

// openCodeTranscript is the transcript of a projected screen: the border and
// footer below it redraw on their own, so they are no evidence.
func openCodeTranscript(screen string) string {
	lines := strings.Split(withoutLastComposerLine(screen), "\n")
	if end := openCodeBorderRow(lines); end >= 0 {
		lines = lines[:end]
	}
	return strings.Join(lines, "\n")
}

// openCodeStored counts the prompts of target's session that are message, word
// for word: OpenCode writes a message it takes to its store, queued or not. A
// target whose session, or whose store, pfm does not know counts none.
func openCodeStored(ctx context.Context, target Target, message string) (int, error) {
	if target.ID == "" {
		return 0, nil
	}
	values, err := paths.Resolve()
	if err != nil {
		return 0, fmt.Errorf("resolve the OpenCode stores: %w", err)
	}
	count, want := 0, normalizeSpace(message)
	for _, root := range values.Roots[pfmengine.OpenCode] {
		texts, err := index.ReadOpenCodeTexts(ctx, root, []string{target.ID})
		if errors.Is(err, index.ErrNoOpenCodeStore) {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("read the messages of OpenCode chat %s: %w", target.ID, err)
		}
		for _, text := range texts[target.ID] {
			if text.User && normalizeSpace(text.Text) == want {
				count++
			}
		}
	}
	return count, nil
}

// awaitOpenCodeLanded re-reads the window until landed says the message is in:
// OpenCode empties the composer a moment before it draws the message. It presses
// nothing, and returns the last screen it read.
func (engine *Engine) awaitOpenCodeLanded(
	ctx context.Context, target Target, after string, landed func(string) (bool, error),
) (string, bool, error) {
	for range engine.options.EnterTries {
		if in, err := landed(after); in || err != nil {
			return after, in, err
		}
		engine.sleepContext(ctx, engine.options.EnterSettle)
		var err error
		if after, err = herdrRawCapture(ctx, target, ""); err != nil {
			return after, false, err
		}
	}
	in, err := landed(after)
	return after, in, err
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
