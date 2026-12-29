package transcript

import (
	"os"
	"path/filepath"
	"testing"
)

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
