package herdr

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTabGlyphDefaultsOnlyNeedsYouMoves(t *testing.T) {
	for _, tc := range []struct {
		state string
		want  TabFrames
	}{
		{"blocked", TabFrames{"🔴", "⭕"}},
		{"done", TabFrames{"🟡"}},
		{"working", TabFrames{"🔵"}},
		{"idle", TabFrames{"⚪"}},
		{"error", TabFrames{"🟥", "❌"}},
		{"dead", TabFrames{"⬛"}},
		{"unknown", TabFrames{"❔"}},
	} {
		t.Run(tc.state, func(t *testing.T) {
			if !slices.Contains(TabGlyphKeys(), tc.state) {
				t.Fatalf("tab glyph keys lack %q", tc.state)
			}
			got := (TabGlyphs{}).frames(tc.state)
			if !slices.Equal(got, tc.want) {
				t.Errorf("default %s frames = %q, want %q", tc.state, got, tc.want)
			}
			if err := ValidTabFrames(got); err != nil {
				t.Errorf("default %s frames are invalid: %v", tc.state, err)
			}
		})
	}
}

func TestParseTabGlyphsDoneFrames(t *testing.T) {
	for _, content := range []string{`{"done":"⭐"}`, `{"done":"🟡"}`} {
		var values map[string]TabFrames
		must(t, json.Unmarshal([]byte(content), &values))
		glyphs, err := ParseTabGlyphs(values)
		if err != nil {
			t.Fatalf("parse %s: %v", content, err)
		}
		if !slices.Equal(glyphs.frames("done"), values["done"]) {
			t.Errorf("done frames = %q, want %q", glyphs.frames("done"), values["done"])
		}
		encoded := got(json.Marshal(glyphs))(t)
		if string(encoded) != content {
			t.Errorf("done frames encoded as %s, want %s", encoded, content)
		}
		var decoded TabGlyphs
		must(t, json.Unmarshal(encoded, &decoded))
		if !slices.Equal(decoded.frames("done"), values["done"]) {
			t.Errorf("decoded done frames = %q, want %q", decoded.frames("done"), values["done"])
		}
		values["done"][0] = "⬛"
		if glyphs.frames("done")[0] == "⬛" {
			t.Error("parsed done frames share the caller's backing array")
		}
	}
}

func TestParseTabGlyphsOnlyBlockedAndErrorMayAnimate(t *testing.T) {
	for state, want := range map[string]string{"working": "tab glyph \"working\": tab state \"working\" requires exactly one frame: only blocked and error may animate", "done": "tab glyph \"done\": tab state \"done\" requires exactly one frame: only blocked and error may animate", "idle": "tab glyph \"idle\": tab state \"idle\" requires exactly one frame: only blocked and error may animate", "dead": "tab glyph \"dead\": tab state \"dead\" requires exactly one frame: only blocked and error may animate", "unknown": "tab glyph \"unknown\": tab state \"unknown\" requires exactly one frame: only blocked and error may animate"} {
		t.Run(state, func(t *testing.T) {
			_, err := ParseTabGlyphs(map[string]TabFrames{state: {"🔵", "⚪"}})
			if got := fmt.Sprint(err); got != want {
				t.Errorf("animated %s: error = %q, want %q", state, got, want)
			}
		})
	}
}

// Blocked and error pulses stay red: a hollow or lighter off frame, never the old white square.
func TestTabGlyphDefaultsPulseInTheirOwnColour(t *testing.T) {
	for state, want := range map[string][2]string{"blocked": {"🔴", "⭕"}, "error": {"🟥", "❌"}} {
		on := DecoratedTabLabel("Chat", state, "emoji", 0, TabGlyphs{})
		off := DecoratedTabLabel("Chat", state, "emoji", 1, TabGlyphs{})
		if on != want[0]+" Chat" || off != want[1]+" Chat" {
			t.Errorf("%s pulse = %q / %q, want %q / %q", state, on, off, want[0]+" Chat", want[1]+" Chat")
		}
	}
}

// A theme's frames draw each state's frames; a state left out keeps its default; text mode ignores them.
func TestTabGlyphsFromTheThemeDrawEveryFrame(t *testing.T) {
	glyphs := got(ParseTabGlyphs(map[string]TabFrames{
		TabGlyphBlocked: {"🟣", "🔘"}, TabGlyphWorking: {"⏳"}, TabGlyphError: {"🟥", "⛔", "💥"},
	}))(t)
	for _, tc := range []struct {
		state string
		frame int
		want  string
	}{
		{"blocked", 0, "🟣 Chat"},
		{"blocked", 1, "🔘 Chat"},
		{"blocked", 2, "🟣 Chat"},
		{"working", 0, "⏳ Chat"},
		{"working", 5, "⏳ Chat"},
		{"error", 1, "⛔ Chat"},
		{"error", 2, "💥 Chat"},
		{"error", 3, "🟥 Chat"},
		{"idle", 0, "⚪ Chat"},
		{"dead", 0, "⬛ Chat"},
		{"mystery", 0, "❔ Chat"},
	} {
		if got := DecoratedTabLabel("Chat", tc.state, "emoji", tc.frame, glyphs); got != tc.want {
			t.Errorf("%s frame %d = %q, want %q", tc.state, tc.frame, got, tc.want)
		}
	}
	if got := DecoratedTabLabel("Chat", "blocked", "text", 1, glyphs); got != "[ ] Chat" {
		t.Errorf("text mode with theme glyphs = %q, want the text marker", got)
	}
	if got := tabFrame("working", "text", 3, glyphs); got != 0 {
		t.Errorf("text mode working plays frame %d, want the still 0", got)
	}
	if got := DecoratedTabLabel("Chat", "blocked", TabStatusOff, 0, glyphs); got != "Chat" {
		t.Errorf("off mode with theme glyphs = %q, want the bare name", got)
	}
}

// The frame is the half-second count modulo the frames, so two painters at one moment draw the same.
func TestTabFrameFollowsTheWallClock(t *testing.T) {
	glyphs := TabGlyphs{Blocked: TabFrames{"🌑", "🌒", "🌓", "🌔", "🌕", "🌖", "🌗", "🌘"}}
	for _, tc := range []struct {
		millis int64
		want   int
	}{{0, 0}, {499, 0}, {500, 1}, {3_999, 7}, {4_000, 0}, {1_000_000_100, 0}, {1_000_001_600, 3}} {
		if got := tabFrame("blocked", "emoji", TabTick(tc.millis), glyphs); got != tc.want {
			t.Errorf("blocked at %d ms plays frame %d, want %d", tc.millis, got, tc.want)
		}
	}
}

// Frames read as a string or array, and one frame writes back as a string: both spellings round-trip.
func TestTabFramesReadAStringOrAnArray(t *testing.T) {
	var glyphs TabGlyphs
	must(t, json.Unmarshal([]byte(`{"idle":"🌿","blocked":["🔴","⭕"],"dead":["⬛"]}`), &glyphs))
	want := TabGlyphs{Idle: TabFrames{"🌿"}, Blocked: TabFrames{"🔴", "⭕"}, Dead: TabFrames{"⬛"}}
	if !slices.Equal(glyphs.Idle, want.Idle) || !slices.Equal(glyphs.Blocked, want.Blocked) ||
		!slices.Equal(glyphs.Dead, want.Dead) {
		t.Fatalf("decoded %+v, want %+v", glyphs, want)
	}
	content := got(json.Marshal(glyphs))(t)
	if string(content) != `{"idle":"🌿","blocked":["🔴","⭕"],"dead":"⬛"}` {
		t.Errorf("encoded %s", content)
	}
	var empty TabFrames
	if err := json.Unmarshal([]byte(`[]`), &empty); err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("an empty array decodes to %#v, %v: want an empty, non-nil list ValidTabFrames refuses", empty, err)
	}
	for _, bad := range []string{`1`, `{"a":"b"}`, `[1]`} {
		var frames TabFrames
		if err := json.Unmarshal([]byte(bad), &frames); err == nil ||
			!strings.Contains(err.Error(), "a glyph string or an array of glyph frames") {
			t.Errorf("%s decodes to %#v, %v: want the shape named", bad, frames, err)
		}
	}
}

// A multi-rune glyph takes its width from the base, survives cleaning, and is never renamed again.
func TestTabGlyphOfManyRunesKeepsTheLabelInsideTheCap(t *testing.T) {
	for _, glyph := range []string{"👩‍💻", "🏳️‍🌈", "‼️", strings.Repeat("x", MaxTabGlyphRunes)} {
		glyphs, err := ParseTabGlyphs(map[string]TabFrames{TabGlyphBlocked: {glyph}})
		if err != nil {
			t.Fatalf("%q: %v", glyph, err)
		}
		long := DecoratedTabLabel(strings.Repeat("界", 100), "blocked", "emoji", 0, glyphs)
		if utf8.RuneCountInString(long) != MaxTitleRunes || !strings.HasPrefix(long, glyph+" 界") {
			t.Errorf("%q: truncated label = %q (%d runes)", glyph, long, utf8.RuneCountInString(long))
		}
		if TabLabel(long) != long {
			t.Errorf("%q: cleaning rewrites the label %q to %q", glyph, long, TabLabel(long))
		}
	}
}

// The base is cut against the widest frame, so the name does not jitter and every frame fits the cap.
func TestTabFramesOfMixedWidthsKeepOneBase(t *testing.T) {
	frames := TabFrames{"🔴", strings.Repeat("x", MaxTabGlyphRunes), "‼️"}
	glyphs := got(ParseTabGlyphs(map[string]TabFrames{TabGlyphBlocked: frames}))(t)
	var bases []string
	for frame, glyph := range frames {
		label := DecoratedTabLabel(strings.Repeat("界", 100), "blocked", "emoji", frame, glyphs)
		base, found := strings.CutPrefix(label, glyph+" ")
		if !found || utf8.RuneCountInString(label) > MaxTitleRunes {
			t.Fatalf("frame %d: label %q (%d runes)", frame, label, utf8.RuneCountInString(label))
		}
		bases = append(bases, base)
	}
	if bases[0] != bases[1] || bases[1] != bases[2] {
		t.Errorf("the base shifts between frames: %q", bases)
	}
}

// No trailing space after the cut: Herdr's cleaned label must equal pfm's, or it reads as the user's.
func TestTabLabelCutOnASpaceSurvivesCleaning(t *testing.T) {
	for _, frames := range []TabFrames{
		{"🔴"},
		{strings.Repeat("x", MaxTabGlyphRunes)},
		{"🔴", strings.Repeat("x", MaxTabGlyphRunes), "‼️"},
	} {
		glyphs, err := ParseTabGlyphs(map[string]TabFrames{TabGlyphBlocked: frames})
		if err != nil {
			t.Fatalf("%q: %v", frames, err)
		}
		widest := 0
		for _, frame := range frames {
			widest = max(widest, utf8.RuneCountInString(frame))
		}
		limit := MaxTitleRunes - widest - 1
		base := strings.Repeat("a", limit-1) + " " + strings.Repeat("b", 20)
		for frame := range frames {
			label := DecoratedTabLabel(base, "blocked", "emoji", frame, glyphs)
			if TabLabel(label) != label {
				t.Errorf("%q frame %d: cleaning rewrites the label %q to %q", frames, frame, label, TabLabel(label))
			}
		}
	}
}

func TestParseTabGlyphsRefusesWhatTheLabelCannotCarry(t *testing.T) {
	for name, tc := range map[string]struct {
		values map[string]TabFrames
		want   []string
	}{
		"empty":         {map[string]TabFrames{TabGlyphBlocked: {""}}, []string{`"blocked"`, "frame 0", "empty"}},
		"no frames":     {map[string]TabFrames{TabGlyphWorking: {}}, []string{`"working"`, "no frames"}},
		"over the cap":  {map[string]TabFrames{TabGlyphWorking: slices.Repeat(TabFrames{"🌑"}, 13)}, []string{"13 frames", "12"}},
		"over budget":   {map[string]TabFrames{TabGlyphIdle: {strings.Repeat("🟢", 9)}}, []string{`"idle"`, "9 runes", "budget"}},
		"inner space":   {map[string]TabFrames{TabGlyphDead: {"⬛ ⬛"}}, []string{`"dead"`, "whitespace"}},
		"control":       {map[string]TabFrames{TabGlyphError: {"🟥\x1b"}}, []string{`"error"`, "control"}},
		"invalid utf-8": {map[string]TabFrames{TabGlyphWorking: {"\xff"}}, []string{`"working"`, "UTF-8"}},
		"unknown state": {map[string]TabFrames{"blink": {"⭕"}}, []string{`"blink"`, "not a tab state"}},
		"bad frame":     {map[string]TabFrames{TabGlyphBlocked: {"🔴", "⭕", " "}}, []string{`"blocked"`, "frame 2"}},
		"done empty":    {map[string]TabFrames{"done": {}}, []string{`"done"`, "no frames"}},
		"done invalid":  {map[string]TabFrames{"done": {"🟡", " "}}, []string{`"done"`, "frame 1", "whitespace"}},
		"done over cap": {map[string]TabFrames{"done": slices.Repeat(TabFrames{"⭐"}, 13)}, []string{`"done"`, "13 frames"}},
	} {
		glyphs, err := ParseTabGlyphs(tc.values)
		if err == nil {
			t.Errorf("%s: accepted as %+v", name, glyphs)
			continue
		}
		for _, want := range tc.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error %q lacks %q", name, err, want)
			}
		}
	}
	if keys := strings.Join(TabGlyphKeys(), ","); keys != "blocked,dead,done,error,idle,unknown,working" {
		t.Errorf("tab glyph keys = %s", keys)
	}
}

// The painter records the tick's theme frame, so a name writer's rename keeps the theme's prefix.
func TestTabStatusPaintsAndRenamesWithTheThemeGlyphs(t *testing.T) {
	f := newTabStatusFixture()
	dir := t.TempDir()
	d := tabObservation("blocked")
	d.Glyphs = TabGlyphs{Blocked: TabFrames{"🟣", "🔘"}}
	for _, phase := range []struct {
		tick int64
		want string
	}{{0, "🟣 Chat"}, {1, "🔘 Chat"}} {
		must(t, last3(reconcileTab(context.Background(), "endpoint", dir, d, phase.tick, f.call)))
		eq(t, f.label, phase.want, "tick %d: tab reads", phase.tick)
	}
	must(t, writeSoleTabLabel(
		context.Background(), "endpoint", dir, d.Tab, "Named", true, func() uint64 { return 1 }, f.call,
	))
	eq(t, f.label, "🔘 Named", "a name writer's rename reads")
	// A theme switch shows on the next paint.
	d.Name, d.Glyphs = "Named", TabGlyphs{}
	must(t, last3(reconcileTab(context.Background(), "endpoint", dir, d, 0, f.call)))
	eq(t, f.label, "🔴 Named", "after the theme dropped its glyphs the tab reads")
}
