package reload

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// thenTailRunes is how much of the follow-up's end proves it whole: the cursor
// stands there, so it stays in view when a long draft scrolls.
const thenTailRunes = 40

// thenPartRunes is the shortest stretch from the middle of the follow-up read
// as a piece of it: a shorter one is as likely a person's own word.
const thenPartRunes = 12

// composerHold is what one read of the composer proves about the follow-up.
type composerHold int

const (
	// holdUnread: no composer is drawn, or a menu stands in its place; it proves nothing.
	holdUnread composerHold = iota
	// holdNone: a composer is drawn without the follow-up.
	holdNone
	// holdPart: the composer shows a piece of it and nothing else.
	holdPart
	// holdOurs: the composer shows it, down to its end, and nothing else.
	holdOurs
	// holdMixed: the composer shows it beside text this worker did not put there.
	holdMixed
)

// pasteMark is a collapsed paste's placeholder, its spaces dropped.
var pasteMark = lazyregexp.MustCompile(`(?i)\[pasted(?:text|content)[^\]]*\]`)

// hold reads what the composer in capture proves. styled is asked only when
// other text stands beside the follow-up: an engine's dim hint is none.
func (draft thenDraft) hold(capture string, styled func() (string, error)) (composerHold, error) {
	if !composerDrawn(capture) {
		return holdUnread, nil
	}
	below, bounded := pfmcall.ComposerBoxText(capture)
	if !bounded {
		below = strings.TrimPrefix(composerText(capture), lastReloadComposerLine(capture))
	}
	hold := draft.judge(pfmcall.ComposerDraftText(capture), below, bounded)
	if hold == holdNone && selectorOpen(capture) {
		return holdUnread, nil
	}
	if hold != holdMixed {
		return hold, nil
	}
	frame, err := styled()
	if err != nil {
		return holdMixed, fmt.Errorf("read composer styling beside the follow-up: %w", err)
	}
	below, stillBounded := pfmcall.ComposerBoxText(frame)
	if stillBounded != bounded {
		return holdMixed, nil
	}
	if !bounded {
		plain := pfmcall.WithoutDim(frame)
		return draft.judge(pfmcall.ComposerDraftText(pfmcall.WithoutDim(lastReloadComposerLine(frame))),
			strings.TrimPrefix(composerText(plain), lastReloadComposerLine(plain)), bounded), nil
	}
	return draft.judge(pfmcall.ComposerDraftText(pfmcall.WithoutDim(lastReloadComposerLine(frame))),
		pfmcall.WithoutDim(below), bounded), nil
}

// judge compares the composer's marker row and the rows below it with the
// follow-up, spaces aside: the box wraps a draft anywhere. Rows below a
// composer with no closing rule may be the engine's status text, so there the
// marker row alone tells foreign text.
func (draft thenDraft) judge(row, below string, bounded bool) composerHold {
	want := squashSpace(draft.text)
	row, below = squashSpace(row), squashSpace(ansi.Strip(below))
	shown := row + below
	if shown == "" || !bounded && row == "" && want != "" && !startsBlank(draft.text) {
		return holdNone
	}
	tail := []rune(want)
	tail = tail[max(0, len(tail)-thenTailRunes):]
	whole := strings.Contains(shown, string(tail))
	marks := pasteMark.FindAllStringIndex(shown, -1)
	switch {
	case !whole && len(marks) == 0:
		piece := shown
		if !bounded {
			piece = row
		}
		// Typed text lands from its start; a later stretch is ours only when long.
		if piece != "" && strings.Contains(want, piece) &&
			(strings.HasPrefix(want, piece) || len([]rune(piece)) >= thenPartRunes) {
			return holdPart
		}
		return holdNone
	case !bounded:
		shown = row
		marks = pasteMark.FindAllStringIndex(row, -1)
	}
	if len(marks) == 0 {
		if bounded && strings.HasSuffix(want, shown) || !bounded && strings.Contains(want, shown) {
			return holdOurs
		}
		return holdMixed
	}
	// A collapsed paste stands for a stretch of the text: what is drawn before
	// the first mark must open the follow-up, what is drawn after the last end it.
	head, end := shown[:marks[0][0]], shown[marks[len(marks)-1][1]:]
	// An open composer's marker row is the draft's first line: what follows the
	// mark there stands inside the follow-up, not at its end.
	if strings.HasPrefix(want, head) &&
		(bounded && strings.HasSuffix(want, end) || !bounded && strings.Contains(want, end)) {
		return holdOurs
	}
	return holdMixed
}

// startsBlank reports a text whose first line draws nothing on the marker row.
func startsBlank(text string) bool {
	first, _, _ := strings.Cut(text, "\n")
	return strings.TrimSpace(first) == ""
}
