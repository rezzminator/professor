package statusline

import (
	"strings"
	"time"
)

// unmeasuredCacheText is the cache segment when the model's provider
// names no cache lifetime (a gpt- model through the gateway's chatgpt route):
// the hit share of the newest completed call, and in the window's place a muted
// 💾∅. It is neither the warning "?" (a transcript read with no request to
// count from) nor the failure "!" (a transcript we could not read): the window
// is unknown by nature, so the time since the newest request stands where a
// countdown would, 💾∅12m05s 87%, and a zero asked leaves it out. hit < 0 means
// no completed call yet: no share, and 💾– when there was no request either.
func unmeasuredCacheText(hit int, asked, now time.Time) string {
	text := "💾∅"
	switch {
	case !asked.IsZero():
		text += spanText(now.Sub(asked))
	case hit < 0:
		text = "💾–"
	}
	text = cMuted + text + reset
	if hit < 0 {
		return text
	}
	return text + " " + cacheHitText(hit, false)
}

// openAIModel is true for a model OpenAI serves, whose id opens with gpt-: its
// cache has no lifetime a transcript records, unlike Anthropic's cache_creation
// split.
func openAIModel(model string) bool {
	return strings.HasPrefix(modelVersion(model), "gpt-")
}
