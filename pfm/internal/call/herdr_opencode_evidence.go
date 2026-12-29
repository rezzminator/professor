package call

import (
	"slices"
	"strings"
	"unicode"

	"github.com/rezzminator/professor/pfm/internal/index"
)

// openCodeEvidence is how many letters and digits a transcript row, or a part of
// a message, holds before it tells one chat from another.
const openCodeEvidence = 24

// openCodeShownBy is the one session whose texts account for every row of
// transcript that any of them holds: a bordered block is a whole prompt, or a
// long enough part of one, and any other row part of an answer. It is "" when no
// row is held, or when several sessions hold them all or none does.
func openCodeShownBy(transcript string, texts map[string][]index.OpenCodeText) string {
	prompts, answers := map[string][]string{}, map[string]string{}
	left := map[string]bool{}
	for id, held := range texts {
		left[id] = true
		for _, text := range held {
			if text.User {
				prompts[id] = append(prompts[id], openCodeLetters(text.Text))
			} else {
				answers[id] += openCodeLetters(text.Text) + "\n"
			}
		}
	}
	told := false
	narrow := func(holds func(id string) bool) {
		if held := slices.ContainsFunc(openCodeKeys(texts), holds); !held {
			return
		}
		told = true
		for id := range left {
			if !holds(id) {
				delete(left, id)
			}
		}
	}
	// A block at the top of the screen may be the end of a prompt scrolled off.
	block, whole := "", false
	flush := func() {
		if row := openCodeLetters(block); row != "" {
			narrow(func(id string) bool {
				return slices.ContainsFunc(prompts[id], func(prompt string) bool {
					return whole && prompt == row ||
						len([]rune(row)) >= openCodeEvidence && strings.Contains(prompt, row)
				})
			})
		}
		block, whole = "", true
	}
	for line := range strings.SplitSeq(transcript, "\n") {
		if text, bordered := strings.CutPrefix(strings.TrimSpace(line), "┃"); bordered {
			block += text
			continue
		}
		flush()
		if row := openCodeLetters(line); len([]rune(row)) >= openCodeEvidence {
			narrow(func(id string) bool { return strings.Contains(answers[id], row) })
		}
	}
	flush()
	if !told || len(left) != 1 {
		return ""
	}
	return openCodeKeys(left)[0]
}

func openCodeKeys[V any](byID map[string]V) []string {
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	return ids
}

// openCodeLetters is text's letters and digits alone: the same for a text as
// stored and as drawn, whatever its markup, borders and line breaks.
func openCodeLetters(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, text)
}
