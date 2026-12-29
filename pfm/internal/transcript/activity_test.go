package transcript

import (
	"context"
	"testing"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// The age of a chat's activity is its newest turn row's stamp: every read
// (whole, incremental, state-only) gives the same one.
func TestLastTurnIsTheNewestTurnRow(t *testing.T) {
	const (
		turn  = "2026-01-01T00:00:00Z"
		later = "2026-01-02T00:00:00Z"
	)
	claudeTurn := `{"type":"user","timestamp":"` + turn + `","message":{"content":"go"}}`
	codexTurn := `{"type":"event_msg","timestamp":"` + turn + `","payload":{"type":"task_complete"}}`
	claude := func(row string) string { return claudeTurn + "\n" + row + "\n" }
	codex := func(row string) string { return codexTurn + "\n" + row + "\n" }
	stamped := `"timestamp":"` + later + `"`
	for _, testCase := range []struct {
		name, content, want string
		engine              pfmengine.ID
	}{
		{"assistant", claude(`{"type":"assistant",` + stamped + `,"message":{"model":"claude-a"}}`), later, pfmengine.Claude},
		{"tool result", claude(`{"type":"user",` + stamped + `,"message":{"content":[{"type":"tool_result"}]}}`), later, pfmengine.Claude},
		{"api error", claude(`{"type":"assistant",` + stamped + `,"isApiErrorMessage":true,"message":{"model":"<synthetic>"}}`), later, pfmengine.Claude},
		{"bookkeeping", claude(`{"type":"permission-mode",` + stamped + `}`), turn, pfmengine.Claude},
		{"system", claude(`{"type":"system","subtype":"stop_hook_summary",` + stamped + `}`), turn, pfmengine.Claude},
		{"meta", claude(`{"type":"user","isMeta":true,` + stamped + `}`), turn, pfmengine.Claude},
		{"sidechain", claude(`{"type":"assistant","isSidechain":true,` + stamped + `}`), turn, pfmengine.Claude},
		{"compact summary", claude(`{"type":"user","isCompactSummary":true,` + stamped + `}`), turn, pfmengine.Claude},
		{"compacted output", claude(`{"type":"user","repeatsCompactSummary":true,` + stamped + `}`), turn, pfmengine.Claude},
		{"compact command", claude(`{"type":"user",` + stamped + `,"message":{"content":"<command-name>/compact</command-name>"}}`), turn, pfmengine.Claude},
		{"reload command", claude(`{"type":"user",` + stamped + `,"message":{"content":"<command-name>/reload-plugins</command-name>"}}`), turn, pfmengine.Claude},
		{"command message", claude(`{"type":"user",` + stamped + `,"message":{"content":"<command-message>init</command-message>"}}`), turn, pfmengine.Claude},
		{"command output", claude(`{"type":"user",` + stamped + `,"message":{"content":"<local-command-stdout>Reloaded</local-command-stdout>"}}`), turn, pfmengine.Claude},
		{"hook row", claude(`{"type":"user","rowSource":"hook",` + stamped + `}`), turn, pfmengine.Claude},
		{"unmarked compaction", claude(`{"type":"user",` + stamped + `,"message":{"content":"[forward-compaction: facts] x"}}`), turn, pfmengine.Claude},
		{"hook answer", claude(`{"type":"assistant",` + stamped + `,"message":{"id":"msg_hook_1"}}`), turn, pfmengine.Claude},
		{"reopen filler", claude(`{"type":"assistant",` + stamped + `,"message":{"model":"<synthetic>"}}`), turn, pfmengine.Claude},
		{"older row after", claude(`{"type":"user","timestamp":"2025-12-31T00:00:00Z"}`), turn, pfmengine.Claude},
		{"no stamp", `{"type":"user","message":{"content":"go"}}` + "\n", "", pfmengine.Claude},
		{"codex answer", codex(`{"type":"response_item",` + stamped + `,"payload":{"type":"message","role":"assistant"}}`), later, pfmengine.Codex},
		{"codex injected", codex(`{"type":"response_item",` + stamped + `,"payload":{"type":"message","role":"user"}}`), turn, pfmengine.Codex},
		{"codex tokens", codex(`{"type":"event_msg",` + stamped + `,"payload":{"type":"token_count"}}`), turn, pfmengine.Codex},
		{"codex compacted", codex(`{"type":"compacted",` + stamped + `,"payload":{}}`), turn, pfmengine.Codex},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var want int64
			if testCase.want != "" {
				at, err := time.Parse(time.RFC3339, testCase.want)
				if err != nil {
					t.Fatal(err)
				}
				want = at.UnixNano()
			}
			path := writeTranscript(t, "chat.jsonl", testCase.content)
			for name, reader := range map[string]*Reader{"whole": nil, "incremental": new(Reader)} {
				reading, err := reader.Read(context.Background(), path, string(testCase.engine), TextCap)
				if err != nil || reading.Meta.LastTurnUnixNS != want {
					t.Fatalf("%s read of %s: LastTurnUnixNS = %d (error %v), want %d",
						name, path, reading.Meta.LastTurnUnixNS, err, want)
				}
			}
		})
	}
}

// A Codex turn begins at its task_started, however many rows follow and
// whether or not the turn before it recorded an end.
func TestCodexTurnStartsAtItsTaskStarted(t *testing.T) {
	row := func(at, payload string) string {
		return `{"type":"event_msg","timestamp":"2026-01-01T` + at + `Z","payload":{"type":"` + payload + `"}}` + "\n"
	}
	path := writeTranscript(t, "rollout.jsonl", row("00:00:00", "task_started")+row("00:00:01", "task_complete")+
		row("00:30:00", "task_started")+row("00:30:01", "function_call")+
		row("01:00:00", "task_started")+row("01:00:01", "user_message")+row("02:00:00", "function_call"))
	for name, reader := range map[string]*Reader{"whole": nil, "incremental": new(Reader)} {
		reading, err := reader.Read(context.Background(), path, string(pfmengine.Codex), TextCap)
		if got := reading.Meta.OpenTurnStart(); err != nil || got != "2026-01-01T01:00:00Z" {
			t.Fatalf("%s read of %s: turn started %q (error %v), want 2026-01-01T01:00:00Z", name, path, got, err)
		}
	}
}
