package gather

import (
	"strings"
	"testing"
)

// A pane title is the chat's name ONLY while it carries OpenCode's own
// prefix. Until the TUI writes its first title escape the pane wears whatever
// the terminal put there — on a live host that is the MACHINE HOSTNAME — and
// returning that whole named a running chat after the box it runs on.
func TestOpenCodePaneNameAnswersOnlyForAPrefixedTitle(t *testing.T) {
	tests := map[string]string{
		"OC | P:OPENCODE": "P:OPENCODE",
		"OC | ":           "",
		"P:OPENCODE":      "",
		"my-host-01":      "",
		"":                "",
	}
	for title, want := range tests {
		if got := OpenCodePaneName(title); got != want {
			t.Fatalf("OpenCodePaneName(%q) = %q, want %q", title, got, want)
		}
	}
}

// A title of 40 UTF-16 units is shown whole, a longer one as its first 37 and
// "...": the cut name answers for every title it opens, never for another.
func TestOpenCodePaneShowsAWholeOrCutTitle(t *testing.T) {
	long := strings.Repeat("a", 37) + "bcde"
	for _, tc := range []struct {
		name, title string
		want        bool
	}{
		{"LAB", "LAB", true},
		{"LAB", "LABBER", false},
		{"", "", false},
		{long[:40], long[:40], true},
		{long[:37] + "...", long, true},
		{long[:37] + "...", "b" + long, false},
		{"wait...", "wait...", true},
		{"wait...", "waiting for it", false},
		{"...", "LAB", false},
		{long[:37] + "...", long[:40], false},
		{strings.Repeat("a", 36) + "\uFFFD...", strings.Repeat("a", 36) + "🚀 launch", true},
	} {
		if got := OpenCodePaneShows(tc.name, tc.title); got != tc.want {
			t.Errorf("OpenCodePaneShows(%q, %q) = %t, want %t", tc.name, tc.title, got, tc.want)
		}
	}
}

func TestOpenCodeUntitledIsOnlyThePlaceholder(t *testing.T) {
	for title, want := range map[string]bool{
		"": true, "New session - 2026-10-16T01:02:03.456Z": true,
		"New session - notes": false, "2026-10-16T01:02:03.456Z": false, "LAB": false,
	} {
		if got := OpenCodeUntitled(title); got != want {
			t.Errorf("OpenCodeUntitled(%q) = %t, want %t", title, got, want)
		}
	}
}
