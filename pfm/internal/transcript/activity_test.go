package transcript

import (
	"context"
	"fmt"
	"strings"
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
			for name, reader := range map[string]*Reader{"whole": nil, "incremental": new(Reader), "state": StateReader()} {
				// The state read takes the file's last turn row, not its newest.
				if name == "state" && testCase.name == "older row after" {
					continue
				}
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
	for name, reader := range map[string]*Reader{"whole": nil, "incremental": new(Reader), "state": StateReader()} {
		reading, err := reader.Read(context.Background(), path, string(pfmengine.Codex), TextCap)
		if got := reading.Meta.OpenTurnStart(); err != nil || got != "2026-01-01T01:00:00Z" {
			t.Fatalf("%s read of %s: turn started %q (error %v), want 2026-01-01T01:00:00Z", name, path, got, err)
		}
	}
}

// TestStateReadPassesOverATurnsInnerRows: a state read decodes few of a long
// turn's rows, and answers what the whole read does, whatever a passed-over row
// quotes and wherever the turn began.
func TestStateReadPassesOverATurnsInnerRows(t *testing.T) {
	at := func(second int) string {
		return time.Date(2026, 1, 1, 0, 0, second, 0, time.UTC).Format(time.RFC3339)
	}
	claude := func(second int, kind, message string) string {
		return fmt.Sprintf(`{"type":%q,"timestamp":%q,"message":{%s}}`, kind, at(second), message)
	}
	codex := func(second int, payload string) string {
		return fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{%s}}`, at(second), payload)
	}
	call := `"id":"m","model":"claude-a","stop_reason":"tool_use","content":[{"type":"tool_use"}]`
	quoted := `"content":[{"type":"tool_result","content":"{\"type\":\"user\"} [Request interrupted end_turn"}]`
	hook := `{"type":"user","rowSource":"hook","isMeta":true,"message":{"content":"Stop hook feedback: go on"}}`
	for _, test := range []struct {
		name   string
		engine pfmengine.ID
		rows   []string
		start  int // the second the open turn began at
	}{
		{"a prompt far back", pfmengine.Claude, []string{
			claude(1, "assistant", `"id":"e","model":"claude-a","stop_reason":"end_turn"`), claude(2, "user", `"content":"go"`),
			claude(3, "assistant", call), claude(4, "user", quoted), `{"type":"system","subtype":"note"}`,
			claude(5, "assistant", call), claude(6, "user", quoted), claude(7, "assistant", call),
		}, 2},
		{"no prompt before the first row", pfmengine.Claude, []string{
			claude(3, "assistant", call), claude(4, "user", quoted), claude(5, "assistant", call), claude(6, "assistant", call),
		}, 3},
		{"an interruption between calls", pfmengine.Claude, []string{
			claude(1, "user", `"content":"go"`), claude(2, "assistant", call),
			claude(3, "user", `"content":[{"type":"tool_result"},{"type":"text","text":"[Request interrupted by user]"}]`),
			claude(4, "assistant", call), claude(5, "assistant", call),
		}, 4},
		{"an error that ended the turn before", pfmengine.Claude, []string{
			claude(1, "user", `"content":"go"`),
			`{"type":"assistant","isApiErrorMessage":true,"timestamp":"` + at(2) + `","message":{"model":"claude-a"}}`,
			claude(4, "assistant", call), claude(5, "assistant", call),
		}, 4},
		{"a stop sequence ended the turn before", pfmengine.Claude, []string{
			claude(1, "user", `"content":"go"`), claude(2, "assistant", `"model":"claude-a","stop_reason":"stop_sequence"`),
			claude(4, "assistant", call), claude(5, "assistant", call),
		}, 4},
		{"an answer ended the turn before", pfmengine.Claude, []string{
			claude(1, "user", `"content":"go"`), claude(2, "assistant", `"id":"e","model":"claude-a","stop_reason":"end_turn"`),
			claude(4, "assistant", call), claude(5, "assistant", call),
		}, 4},
		{"a hook kept the turn going", pfmengine.Claude, []string{
			claude(1, "user", `"content":"go"`), claude(2, "assistant", `"id":"e","model":"claude-a","stop_reason":"end_turn"`),
			hook, claude(4, "assistant", call), claude(5, "assistant", call),
		}, 1},
		{"spaced JSON", pfmengine.Claude, []string{
			`{"type": "user", "timestamp": "` + at(1) + `", "message": {"content": "go"}}`,
			claude(4, "assistant", call), claude(5, "assistant", call),
		}, 1},
		{"codex calls", pfmengine.Codex, []string{
			codex(1, `"type":"task_started","model":"gpt-a"`), codex(2, `"type":"function_call"`),
			codex(3, `"type":"token_count","info":{"last_token_usage":{"total_tokens":9},"model_context_window":100}`),
			codex(4, `"type":"function_call_output"`), codex(5, `"type":"function_call"`), codex(6, `"type":"function_call_output"`),
		}, 1},
		{"codex without a started record", pfmengine.Codex, []string{
			codex(2, `"type":"function_call"`), codex(4, `"type":"function_call_output"`), codex(5, `"type":"function_call"`),
		}, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := writeTranscript(t, "turn.jsonl", strings.Join(test.rows, "\n")+"\n")
			whole, err := (*Reader)(nil).Read(t.Context(), path, string(test.engine), TextCap)
			if err != nil {
				t.Fatal(err)
			}
			state, err := StateReader().Read(t.Context(), path, string(test.engine), TextCap)
			if err != nil {
				t.Fatal(err)
			}
			facts := func(meta Meta) string {
				return fmt.Sprintf(
					"start %s last %d closed %t model %s turn %v context %d/%d",
					meta.OpenTurnStart(),
					meta.LastTurnUnixNS,
					meta.TurnClosed,
					meta.Model,
					meta.CodexTurn,
					meta.ContextTokens,
					meta.ContextWindow,
				)
			}
			if test.engine == pfmengine.Claude { // the state read leaves a Claude chat's context to the whole one
				whole.Meta.ContextTokens, whole.Meta.ContextWindow = state.Meta.ContextTokens, state.Meta.ContextWindow
			}
			if got, want := facts(
				state.Meta,
			), facts(
				whole.Meta,
			); got != want ||
				state.Meta.OpenTurnStart() != at(test.start) {
				t.Fatalf(
					"state read of %s:\n  %s\nwhole read\n  %s\nwant the turn started at %s",
					path,
					got,
					want,
					at(test.start),
				)
			}
		})
	}
}

// A state read passes over, undecoded, a turn's inner rows alone: never a row
// that can settle a fact still open.
func TestStateReadDecodesNoInnerRow(t *testing.T) {
	claude := func(kind, rest string) string { return `{"type":"` + kind + `","message":{` + rest + `}}` }
	codex := func(payload string) string { return `{"type":"event_msg","payload":{` + payload + `}}` }
	inTurn := Meta{LastTurnUnixNS: 1, Model: "m"}
	call := claude("assistant", `"stop_reason":"tool_use"`)
	result := func(text string) string {
		return claude("user", `"content":[{"type":"tool_result"},{"type":"text","text":"`+text+`"}]`)
	}
	for _, test := range []struct {
		name, line  string
		meta        Meta
		codex, done bool // done: the turn's times are settled
		want        bool
	}{
		{name: "a call", line: call, meta: inTurn, want: true},
		{name: "a tool result", line: result("ok"), meta: inTurn, want: true},
		{name: "a row of neither speaker", line: `{"type":"system"}`, want: true},
		{name: "a line stating no type", line: `{}`, meta: inTurn},
		{name: "a prompt", line: claude("user", `"content":"go"`), meta: inTurn},
		{name: "an ended answer", line: claude("assistant", `"stop_reason":"end_turn"`), meta: inTurn},
		{name: "a stop sequence", line: claude("assistant", `"stop_reason":"stop_sequence"`), meta: inTurn},
		{name: "an API error", line: `{"type":"assistant","isApiErrorMessage":true}`, meta: inTurn},
		{name: "an interruption", line: result("[Request interrupted by user]"), meta: inTurn},
		{name: "a call before the last turn row", line: call, meta: Meta{Model: "m"}},
		{name: "a call while the model is unknown", line: call, meta: Meta{LastTurnUnixNS: 1}},
		{name: "a call once the turn is settled", line: call, meta: inTurn, done: true},
		{name: "a codex call", line: codex(`"type":"function_call"`), meta: inTurn, codex: true, want: true},
		{name: "a codex start", line: codex(`"type":"task_started"`), meta: inTurn, codex: true},
		{name: "a codex completion", line: codex(`"type":"task_complete"`), meta: inTurn, codex: true},
		{name: "a codex abort", line: codex(`"type":"turn_aborted"`), meta: inTurn, codex: true},
		{name: "a codex prompt", line: codex(`"type":"user_message"`), meta: inTurn, codex: true},
		{name: "a codex token count", line: codex(`"type":"token_count"`), meta: inTurn, codex: true},
		{name: "a codex model", line: codex(`"model":"gpt-a"`), meta: inTurn, codex: true},
	} {
		fold := metaBackward{meta: &test.meta, codex: test.codex, turnDone: test.done}
		if got := fold.between([]byte(test.line)); got != test.want {
			t.Errorf("%s: between(%s) = %t, want %t", test.name, test.line, got, test.want)
		}
	}
}
