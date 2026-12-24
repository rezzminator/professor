package headless

import (
	"context"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// A working chat says when its current turn began, read from the transcript;
// a turn that ended says nothing.
func TestWorkingStatusSaysWhenItsTurnBegan(t *testing.T) {
	row := func(kind, at, rest string) string {
		return `{"type":"` + kind + `","timestamp":"2026-01-01T` + at + `Z",` + rest + `}`
	}
	prompt := func(at string) string { return row("user", at, `"message":{"content":"go"}`) }
	answer := func(at, id string) string {
		return row(
			"assistant",
			at,
			`"message":{"id":"`+id+`","stop_reason":"end_turn","content":[{"type":"text","text":"done"}]}`,
		)
	}
	tool := func(at string) string {
		return row(
			"assistant",
			at,
			`"message":{"stop_reason":"tool_use","content":[{"type":"tool_use","name":"Bash"}]}`,
		)
	}
	result := func(at string) string {
		return row("user", at, `"message":{"content":[{"type":"tool_result","content":"ok"}]}`)
	}
	hook := func(at string) string {
		return row("user", at, `"isMeta":true,"rowSource":"hook","message":{"content":"Stop hook feedback: again"}`)
	}
	peer := row("user", "03:00:00", `"isMeta":true,"origin":{"kind":"peer"},"message":{"content":"hello"}`)
	queued := row("user", "02:00:00", `"promptSource":"queued","message":{"content":"and this"}`)
	for _, testCase := range []struct {
		name  string
		lines []string
		want  string
	}{
		{"prompt under a long turn", []string{answer("00:00:00", "a"), prompt("01:00:00"), tool("01:00:01"), result("03:00:00"), tool("04:00:00")}, "2026-01-01T01:00:00Z"},
		{"a queued prompt joins the turn", []string{prompt("01:00:00"), tool("01:00:01"), queued, tool("04:00:00")}, "2026-01-01T01:00:00Z"},
		{"a prompt after a turn that never closed", []string{prompt("01:00:00"), tool("01:00:01"), prompt("05:00:00"), tool("05:00:01")}, "2026-01-01T05:00:00Z"},
		{"a turn no prompt row opened", []string{prompt("01:00:00"), answer("01:00:01", "a"), peer, tool("03:00:02")}, "2026-01-01T03:00:02Z"},
		{"a Stop hook keeps the turn going", []string{answer("00:00:00", "z"), prompt("01:00:00"), tool("01:00:01"), answer("02:00:00", "a"), answer("02:00:00", "a"), hook("02:00:01"), tool("02:00:02")}, "2026-01-01T01:00:00Z"},
		{"an ended turn", []string{prompt("01:00:00"), answer("01:00:01", "a")}, ""},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			path := writeChat(t, testCase.lines...)
			for name, reader := range map[string]*transcript.Reader{
				"whole": nil, "incremental": new(transcript.Reader), "state": transcript.StateReader(),
			} {
				status, err := InspectWith(
					context.Background(),
					Chat{Name: "seat", Engine: "cc", Path: path, Live: true},
					time.Now(),
					reader,
				)
				if err != nil || status.TurnStartedAt != testCase.want {
					t.Fatalf("%s read of %s: turn_started_at = %q state %s (error %v), want %q",
						name, path, status.TurnStartedAt, status.State, err, testCase.want)
				}
			}
		})
	}
}
