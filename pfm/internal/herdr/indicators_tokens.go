package herdr

import "fmt"

// The sidebar state indicators pfm paints into Herdr. Herdr's own state_icon
// cannot blink and cannot hide its idle glyph, so pfm reports one custom
// token per pane and per workspace, the one its Herdr agent_status maps to:
// idle carries none, blocked carries its token only in the on-phase of the
// blink. The user's sidebar rows name these tokens as `$pfm_working` and the
// rest; themesync keeps each one's fg equal to the Claude theme's hue.
const (
	IndicatorWorking = "pfm_working"
	IndicatorBlocked = "pfm_blocked"
	IndicatorDone    = "pfm_done"
	IndicatorUnknown = "pfm_unknown"
)

// The glyph each indicator token carries.
const (
	GlyphWorking = "●"
	GlyphBlocked = "●"
	GlyphDone    = "✓"
	GlyphUnknown = "○"
)

// IndicatorChats is the workspace token holding how many chats the space has
// open ("5 chats"); a space with none carries no token. It is no state mark,
// so IndicatorTokens leaves it out and the theme sync never colors it.
const IndicatorChats = "pfm_chats"

// IndicatorTokens lists every indicator token, in sidebar order.
func IndicatorTokens() []string {
	return []string{IndicatorWorking, IndicatorBlocked, IndicatorDone, IndicatorUnknown}
}

// wantedIndicators is the indicator tokens a target in status carries: none
// for idle, and for blocked none in the blink's off-phase. known is false for
// a status Herdr does not document, which is painted as unknown.
func wantedIndicators(status string, blinkOn bool) (tokens map[string]string, known bool) {
	switch status {
	case "idle":
		return nil, true
	case "working":
		return map[string]string{IndicatorWorking: GlyphWorking}, true
	case "blocked":
		if blinkOn {
			return map[string]string{IndicatorBlocked: GlyphBlocked}, true
		}
		return nil, true
	case agentStatusDone:
		return map[string]string{IndicatorDone: GlyphDone}, true
	case "unknown":
		return map[string]string{IndicatorUnknown: GlyphUnknown}, true
	}
	return map[string]string{IndicatorUnknown: GlyphUnknown}, false
}

// withChatCount adds the IndicatorChats token for chats to want; none for 0.
func withChatCount(want map[string]string, chats int) map[string]string {
	if chats == 0 {
		return want
	}
	if want == nil {
		want = map[string]string{}
	}
	want[IndicatorChats] = fmt.Sprintf("%d chats", chats)
	if chats == 1 {
		want[IndicatorChats] = "1 chat"
	}
	return want
}

// indicatorPatch is the token patch that takes current to want over the
// indicator tokens and IndicatorChats alone: a wanted token that is absent or differs is set, a
// held one that is not wanted is cleared (nil), every other token — another
// source's — is never named. nil when nothing differs.
func indicatorPatch(current, want map[string]string) map[string]*string {
	var patch map[string]*string
	for _, token := range append(IndicatorTokens(), IndicatorChats) {
		glyph, wanted := want[token]
		held, has := current[token]
		switch {
		case wanted && (!has || held != glyph):
			if patch == nil {
				patch = map[string]*string{}
			}
			patch[token] = &glyph
		case !wanted && has:
			if patch == nil {
				patch = map[string]*string{}
			}
			patch[token] = nil
		}
	}
	return patch
}
