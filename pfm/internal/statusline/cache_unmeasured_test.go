package statusline

import (
	"path/filepath"
	"testing"
	"time"
)

// The first request of an OpenAI chat counts before any call completed; a sub-agent's request never does.
func TestOpenAIMainCacheShowsTheTimeSinceTheLastRequest(t *testing.T) {
	r := parityRuntime(t)
	var d input
	d.Model.ID = "gpt-6-luna"
	d.TranscriptPath = filepath.Join(r.Home, "main.jsonl")
	writeFile(t, d.TranscriptPath, requestAt("2026-09-24T10:00:00Z", `"go"`)+"\n"+
		`{"type":"user","isSidechain":true,"timestamp":"2026-09-24T12:00:00Z","message":{"role":"user","content":"go"}}`+"\n")
	now := time.Date(2026, 9, 24, 12, 13, 20, 0, time.UTC)
	got := stripANSICodes(cacheColumn(r, d, transcriptGauge(r, d, "", nil), now))
	wantText(t, "time since the first request", got, " │ 💾∅2h13m")
}
