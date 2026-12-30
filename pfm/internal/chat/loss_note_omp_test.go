package chat

import (
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestLossNoteReadsAnOMPSession(t *testing.T) {
	const (
		prompt = `{"type":"message","id":"1","message":{"role":"user","content":"hi"}}` + "\n"
		agent  = `{"type":"message","id":"1","message":{"role":"user","content":"hi","attribution":"agent"}}` + "\n"
		task   = `{"type":"message","id":"2","message":{"role":"assistant","stopReason":"toolUse",` +
			`"content":[{"type":"toolCall","id":"t1","name":"task"}]}}` + "\n"
		result = `{"type":"message","id":"3","message":{"role":"toolResult",` +
			`"toolCallId":"t1","toolName":"task","content":[]}}` + "\n"
		answer = `{"type":"message","id":"4","message":{"role":"assistant",` +
			`"stopReason":"stop","content":[{"type":"text","text":"ok"}]}}` + "\n"
		failed = `{"type":"message","id":"4","message":{"role":"assistant","stopReason":"error","content":[]}}` + "\n"
	)
	for _, test := range []struct{ name, body, want string }{
		{"answered", prompt + task + result + answer, ""},
		{"unanswered", prompt, lostUnanswered},
		{"a message omp wrote itself", agent, ""},
		{"a turn that failed", prompt + failed, lostUnanswered},
		{"a sub-agent at work", prompt + task, lostSubagent},
	} {
		note, err := lossNote(t.Context(), writeOMPChat(t, t.TempDir(), test.body), pfmengine.OMP)
		if err != nil || note != test.want {
			t.Errorf("%s: %q, %v; want %q", test.name, note, err, test.want)
		}
	}
}
