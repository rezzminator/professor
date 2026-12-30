package herdr

import (
	"context"
	"testing"
)

func TestTabBase(t *testing.T) {
	for _, test := range [][2]string{
		{"🕵️ AGENT: x", "AGENT: x"},
		{"🏘️ G", "G"},
		{"🧑‍🏫 PROF: x", "PROF: x"},
		{"🎨 SUIT: x", "🎨 SUIT: x"},
		{"⭐️ STAR", "⭐️ STAR"}, // wide without the selector too
		{"fix ⚠️ the 🏘️ gate", "fix the gate"},
		{"🎨 🕵️ x", "🎨 x"},
		{"🕵️", "🕵️"},
		{"🕵️ 🧑‍🏫", "🕵️ 🧑‍🏫"},
		{"日本 chat", "日本 chat"},
		{"two  spaces", "two  spaces"}, // nothing dropped, nothing tidied
		{" \t", ""},
		{"", ""},
	} {
		got := TabBase(test[0])
		eq(t, got, test[1], "TabBase(%q)", test[0])
		eq(t, TabBase(got), got, "TabBase of its own answer %q", got)
	}
}

// A marker the user configured keeps its emoji, whatever width it has; only the name after it loses one.
func TestTheMarkerKeepsItsEmoji(t *testing.T) {
	glyphs := TabGlyphs{Idle: TabFrames{"🅰️"}}
	label := DecoratedTabLabel("🕵️ AGENT: x", "idle", "emoji", 0, glyphs)
	eq(t, label, "🅰️ AGENT: x", "label")
	line, err := (TabRename{Tab: "w1:t1", Label: label, Seq: 1}).Line()
	must(t, err)
	eq(
		t,
		string(line),
		`{"id":"pfm-1","method":"tab.rename","params":{"tab_id":"w1:t1","label":"🅰️ AGENT: x"}}`,
		"request",
	)
	eq(t, DecoratedTabLabel("🕵️ AGENT: x", "idle", TabStatusOff, 0, glyphs), "AGENT: x", "undecorated label")
}

// Every writer agrees on the label of a name with such an emoji: the first labels the tab, the others leave it,
// and crosschat titling the tab with the bare name is no label of the user's.
func TestANameWithADroppedEmojiIsLabelledOnce(t *testing.T) {
	const name = "🕵️ AGENT: x"
	for _, test := range []struct {
		mode, want string
	}{{"emoji", "🅰️ AGENT: x"}, {TabStatusOff, "AGENT: x"}} {
		t.Run(test.mode, func(t *testing.T) {
			f, dir := newTabStatusFixture(), t.TempDir()
			f.label, f.state = "1", "idle"
			d := tabObservation("idle")
			d.AgentStatus, d.Name, d.Mode, d.SoleNamer = "idle", name, test.mode, true
			d.Glyphs.Idle = TabFrames{"🅰️"}
			var seq uint64
			next := func() uint64 { seq++; return seq }
			announce := func(explicit bool) {
				t.Helper()
				must(t, writeSoleTabLabel(context.Background(), "endpoint", dir, d.Tab, name, explicit, next, f.call))
			}
			paint := func() {
				t.Helper()
				must(t, last3(reconcileTab(context.Background(), "endpoint", dir, d, 0, f.call)))
			}
			announce(true)
			paint()
			eq(t, f.label, test.want, "label")
			renames := len(f.renames)
			paint()
			announce(false)
			announce(true)
			paint()
			eq(t, len(f.renames), renames, "renames once labelled: %q", f.renames)

			f.label = name // crosschat's own title
			paint()
			eq(t, f.label, test.want, "label after crosschat titled the tab")
			f.label = "Mine"
			paint()
			d.Name = "AI title" // an automatic name
			paint()
			want := DecoratedTabLabel("Mine", "idle", test.mode, 0, d.Glyphs)
			eq(t, f.label, want, "a label the user set")
		})
	}
}
