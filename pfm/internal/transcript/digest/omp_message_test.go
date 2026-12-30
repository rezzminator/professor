package digest

import (
	"slices"
	"testing"
)

func TestOMPMessagesDigestByRoleAndStop(t *testing.T) {
	for _, row := range []struct {
		message string
		want    []string
	}{
		{
			`"role":"assistant","content":[{"type":"text","text":"first"},{"type":"text","text":"last"}],` +
				`"stopReason":"stop"`,
			[]string{"reply first", "final last"},
		},
		{`"role":"assistant","content":[{"type":"text","text":"cut"}],"stopReason":"length"`, []string{"final cut"}},
		{
			`"role":"assistant","content":[{"type":"text","text":"look"},{"type":"toolCall","id":"t","name":"grep",` +
				`"arguments":{"pattern":"rose","path":"beds"}}],"stopReason":"toolUse"`,
			[]string{"reply look", "call grep rose beds"},
		},
		{`"role":"assistant","content":[],"stopReason":"aborted"`, []string{"note ABORTED"}},
		{
			`"role":"assistant","content":[],"stopReason":"error","errorMessage":"529"`,
			[]string{"note ENGINE ERROR — 529"},
		},
		{`"role":"assistant","content":[{"type":"thinking"}],"stopReason":"stop"`, []string{}},
		{`"role":"toolResult","toolCallId":"gone","toolName":"read","content":"ok"`, []string{"call read"}},
		{`"role":"pythonExecution","code":"rake()","output":"","exitCode":0`, []string{"call !python rake()"}},
		{`"role":"fileMention","files":[{"path":"a.md"},{"path":"b.md"}]`, []string{"prompt [file a.md, b.md]"}},
		{`"role":"moon"`, []string{}},
	} {
		_, got := ompEvents(t, `{"type":"message","id":"a","parentId":null,"message":{`+row.message+`}}`)
		if !slices.Equal(got, row.want) {
			t.Errorf("%s: events %q, want %q", row.message, got, row.want)
		}
	}
}
