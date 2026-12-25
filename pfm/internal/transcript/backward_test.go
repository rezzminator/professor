package transcript

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// chunkCounter counts the chunks eachLineBackward reads: it asks the context
// before each one.
type chunkCounter struct {
	context.Context
	chunks *int
}

func (counter chunkCounter) Err() error {
	*counter.chunks++
	return counter.Context.Err()
}

// A status read of a long transcript costs its end, never its length: one
// chunk for the facts and one for the newest entry, in a turn or after one.
func TestStateReadCostsTheTranscriptsEnd(t *testing.T) {
	older := `{"type":"user","timestamp":"2026-01-01T00:00:00Z","message":{"content":"` + strings.Repeat(
		"x",
		1000,
	) + `"}}` + "\n"
	head := strings.Repeat(older, int(20*tailReadChunk)/len(older))
	prompt := `{"type":"user","timestamp":"2026-01-01T01:00:00Z","message":{"content":"go"}}` + "\n"
	row := func(reason, block string) string {
		return `{"type":"assistant","timestamp":"2026-01-01T02:00:00Z","message":{"model":"claude-a","stop_reason":"` +
			reason + `","content":[` + block + `]}}` + "\n"
	}
	for name, testCase := range map[string]struct{ end, wantStart string }{
		"in a turn":    {prompt + row("tool_use", `{"type":"tool_use","name":"Bash"}`), "2026-01-01T01:00:00Z"},
		"turn ended":   {prompt + row("end_turn", `{"type":"text","text":"done"}`), ""},
		"next prompt":  {prompt + row("end_turn", `{"type":"text","text":"done"}`) + prompt, "2026-01-01T01:00:00Z"},
		"hook goes on": {prompt + row("end_turn", `{"type":"text","text":"done"}`) + `{"type":"user","isMeta":true,"rowSource":"hook","message":{"content":"Stop hook feedback: again"}}` + "\n", "2026-01-01T01:00:00Z"},
	} {
		t.Run(name, func(t *testing.T) {
			path := writeTranscript(t, "long.jsonl", head+testCase.end)
			chunks := 0
			reading, err := StateReader().Read(
				chunkCounter{context.Background(), &chunks}, path, string(pfmengine.Claude), TextCap)
			if err != nil {
				t.Fatal(err)
			}
			if got := reading.Meta.OpenTurnStart(); got != testCase.wantStart || reading.Meta.Model != "claude-a" ||
				chunks != 2 {
				t.Fatalf("read of %s: turn start %q model %q in %d chunks, want %q claude-a in 2",
					path, got, reading.Meta.Model, chunks, testCase.wantStart)
			}
		})
	}
}

func TestCodexTierIsTheNewestTurns(t *testing.T) {
	turn := func(payload string) string { return `{"type":"turn_context","payload":` + payload + "}\n" }
	other := `{"type":"event_msg","payload":{"type":"user_message","model":"not-a-turn"}}` + "\n"
	for _, tc := range []struct{ name, rollout, model, effort string }{
		{"empty", "", "", ""},
		{"no turn", other, "", ""},
		{"one switched", turn(`{"model":"gpt-a","effort":"low"}`) + turn(`{"model":"gpt-b","effort":"high"}`) + other, "gpt-b", "high"},
		{"broken tail", turn(`{"model":"gpt-a","effort":"low"}`) + `{"type":"turn_context","payl`, "gpt-a", "low"},
		{"no effort", turn(`{"model":"gpt-a"}`), "gpt-a", ""},
	} {
		path := filepath.Join(t.TempDir(), "rollout.jsonl")
		if err := os.WriteFile(path, []byte(tc.rollout), 0o600); err != nil {
			t.Fatal(err)
		}
		model, effort, err := CodexTier(t.Context(), path)
		if err != nil || model != tc.model || effort != tc.effort {
			t.Errorf("%s: CodexTier = %q, %q, %v; want %q, %q", tc.name, model, effort, err, tc.model, tc.effort)
		}
	}
	if _, _, err := CodexTier(t.Context(), filepath.Join(t.TempDir(), "gone.jsonl")); err == nil {
		t.Error("a rollout that cannot be read is an error, never an unstated tier")
	}
}
