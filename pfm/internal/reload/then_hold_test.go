package reload

import (
	"errors"
	"strings"
	"testing"
)

// TestHoldNamesWhatStandsInTheComposer: an Enter goes out only on holdOurs, so
// each row is a composer that must, or must never, get one.
func TestHoldNamesWhatStandsInTheComposer(t *testing.T) {
	const then = "resume the port\nthen run the package tests and report the verdict"
	const rule = "────────────"
	box := func(rows string) string { return "Chat\n" + rule + "\n❯ " + rows + "\n" + rule + "\n  ⏵⏵ on" }
	whole := strings.ReplaceAll(then, "\n", "\n  ")
	failed := errors.New("styling lost")
	for _, row := range []struct {
		name, text, capture, styled string
		styleErr                    error
		want                        composerHold
	}{
		{name: "no composer drawn", capture: "Starting the engine...", want: holdUnread},
		{name: "empty box", capture: box(""), want: holdNone},
		{name: "whole", capture: box(whole), want: holdOurs},
		{name: "wrapped inside words", capture: box("resume the po\n  rt\n  then run the packa\n  ge tests and report the verdict"), want: holdOurs},
		{name: "scrolled to its end", capture: box("then run the package tests and report the verdict"), want: holdOurs},
		{name: "half drawn", capture: box("resume the port"), want: holdPart},
		{name: "a key before it", capture: box("x" + whole), styled: box("x" + whole), want: holdMixed},
		{name: "a key after it", capture: box(whole + "x"), styled: box(whole + "x"), want: holdMixed},
		{name: "a dim hint after it", text: "/compact", capture: box("/compact [instructions]"), styled: box("/compact \x1b[2m[instructions]\x1b[0m"), want: holdOurs},
		{name: "styling unread", capture: box("x" + whole), styleErr: failed, want: holdMixed},
		{name: "collapsed", capture: box("[Pasted text #3 +72 lines]"), want: holdOurs},
		{name: "collapsed with its end drawn", capture: box("[Pasted text #3 +1 lines]the verdict"), want: holdOurs},
		{name: "a key before the collapsed", capture: box("x[Pasted text #3 +72 lines]"), styled: box("x[Pasted text #3 +72 lines]"), want: holdMixed},
		{name: "another draft", capture: box("fix the lint"), want: holdNone},
		{name: "a person's short word the follow-up also holds", capture: box("the"), want: holdNone},
		{name: "a blank first line over an open composer", text: "\nrun the tests", capture: "Codex\n› \n\n  gpt · 72% left", want: holdNone},
		{name: "typed after a collapsed paste in an open composer", capture: "Codex\n› [Pasted text #3 +72 lines] hold on", styled: "Codex\n› [Pasted text #3 +72 lines] hold on", want: holdMixed},
		{name: "the rows below read with the marker row", capture: "Codex\n› x" + whole, styled: "Codex\n› resume the port", want: holdPart},
		{name: "a menu in its place", capture: "Chat\n❯ 1. Allow once\n  2. Deny", want: holdUnread},
		{name: "open composer over status text", capture: "Codex\n› " + whole + "\n\n  gpt · 72% left", want: holdOurs},
		{name: "a key before it in an open composer", capture: "Codex\n› x" + whole, styled: "Codex\n› x" + whole, want: holdMixed},
		{name: "empty open composer over its own word", text: "gpt", capture: "Codex\n› \n\n  gpt · 72% left", want: holdNone},
	} {
		t.Run(row.name, func(t *testing.T) {
			draft := thenDraft{text: then}
			if row.text != "" {
				draft.text = row.text
			}
			got, err := draft.hold(row.capture, func() (string, error) { return row.styled, row.styleErr })
			if got != row.want || !errors.Is(err, row.styleErr) {
				t.Fatalf("hold = %d (%v), want %d (%v) of\n%s", got, err, row.want, row.styleErr, row.capture)
			}
		})
	}
}
