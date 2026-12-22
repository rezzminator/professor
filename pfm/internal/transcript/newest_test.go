package transcript

import (
	"context"
	"os"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// A StateReader reads what a state verdict needs from the transcript's end:
// the newest entry, the file's stat and a Codex rollout's turn record, the
// same turn ReadMeta's whole fold finds, never folding a transcript whole.
func TestStateReaderReadsNoTranscriptWhole(t *testing.T) {
	const (
		started   = `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n"
		completed = `{"type":"event_msg","payload":{"type":"task_complete"}}` + "\n"
		aborted   = `{"type":"event_msg","payload":{"type":"turn_aborted"}}` + "\n"
		prompted  = `{"type":"event_msg","payload":{"type":"user_message","message":"go"}}` + "\n"
		answered  = `{"type":"response_item","payload":{"type":"message","role":"assistant",` +
			`"content":[{"type":"output_text","text":"clean"}]}}` + "\n"
	)
	for _, testCase := range []struct {
		name     string
		engine   pfmengine.ID
		content  string
		wantLast string
		wantTurn CodexTurnState
	}{
		{
			"claude", pfmengine.Claude,
			`{"type":"user","message":{"role":"user","content":"run it"}}` + "\n" +
				`{"type":"assistant","message":{"model":"claude-a","role":"assistant","content":[{"type":"text","text":"done"}]}}` + "\n",
			"A done", CodexTurnUnrecorded,
		},
		{"codex turn ended", pfmengine.Codex, `{"type":"turn_context","payload":{"model":"gpt-x"}}` + "\n" +
			started + answered + completed, "A clean", CodexTurnEnded},
		{"codex turn aborted", pfmengine.Codex, started + answered + aborted, "A [turn aborted: interrupted]", CodexTurnEnded},
		{"codex prompt after an ended turn", pfmengine.Codex, started + answered + completed + prompted, "U go", CodexTurnOpen},
		{"codex prompt in an open turn", pfmengine.Codex, started + prompted + answered, "A clean", CodexTurnOpen},
		{"codex prompt with no turn record", pfmengine.Codex, prompted + answered, "A clean", CodexTurnUnrecorded},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			path := writeTranscript(t, "chat.jsonl", testCase.content)
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			var folded []string
			restore := ObserveWholeReads(func(read string) { folded = append(folded, read) })
			reading, err := StateReader().Read(context.Background(), path, string(testCase.engine), TextCap)
			restore()
			if err != nil {
				t.Fatalf("StateReader().Read(%s) error = %v", path, err)
			}
			want := Reading{Meta: Meta{
				CodexTurn: testCase.wantTurn, SizeBytes: int64(len(testCase.content)),
				ModifiedUnixNS: info.ModTime().UnixNano(),
			}, HasLast: true}
			got := Reading{Meta: reading.Meta, HasLast: reading.HasLast}
			if got != want || Condensed(reading.Last) != testCase.wantLast {
				t.Fatalf("StateReader().Read(%s) = %+v last %q, want %+v last %q",
					path, got, Condensed(reading.Last), want, testCase.wantLast)
			}
			if len(folded) != 0 {
				t.Fatalf("StateReader().Read(%s) folded %v whole, want none", path, folded)
			}
			whole, err := ReadMeta(path, string(testCase.engine))
			if err != nil || whole.CodexTurn != testCase.wantTurn {
				t.Fatalf("ReadMeta(%s).CodexTurn = %v (error %v), want the StateReader's %v",
					path, whole.CodexTurn, err, testCase.wantTurn)
			}
		})
	}
}
