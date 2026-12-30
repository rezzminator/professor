package herdr

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

const (
	emojiPresentation = "\ufe0f" // VARIATION SELECTOR-16
	zeroWidthJoiner   = "\u200d"
)

// TabBase is the base name of a tab labelled for name, before any status marker: TabLabel of name less every
// character Herdr and the terminal give different widths, which would draw the tab bar over its neighbours. A
// name of nothing else keeps them.
func TabBase(name string) string {
	if !strings.Contains(name, emojiPresentation) && !strings.Contains(name, zeroWidthJoiner) {
		return TabLabel(name)
	}
	var kept strings.Builder
	for rest := name; rest != ""; {
		cluster, _ := ansi.FirstGraphemeCluster(rest, ansi.GraphemeWidth)
		rest = rest[len(cluster):]
		if !widthDisputed(cluster) {
			kept.WriteString(cluster)
		}
	}
	if kept.Len() == len(name) {
		return TabLabel(name)
	}
	if base := TabLabel(strings.Join(strings.Fields(kept.String()), " ")); base != "" {
		return base
	}
	return TabLabel(name)
}

// widthDisputed says terminals disagree on cluster's width: a narrow character asked to show as an emoji (🕵️),
// or characters joined into one emoji (🧑‍🏫). A wide one (🎨) is two cells everywhere.
func widthDisputed(cluster string) bool {
	if strings.Contains(cluster, zeroWidthJoiner) {
		return true
	}
	first, _ := utf8.DecodeRuneInString(cluster)
	return strings.Contains(cluster, emojiPresentation) && ansi.StringWidth(string(first)) != 2
}
