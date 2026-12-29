package main

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
)

// `pfm chat schedule` keeps pfm's parsing and prints pfm's lines from crosschat's schedules.
func TestScheduleVerbsAnswerFromCrosschat(t *testing.T) {
	jailTest(t)
	t.Setenv("CHAT_SENDER_SESSION", "")
	resolved := chatrouter.FakeAnswer{JSON: map[string]any{
		"chat_id": "c-1", "session_id": "s-1", "state": "idle",
	}}
	failed := func(exit int, text string) chatrouter.FakeAnswer {
		return chatrouter.FakeAnswer{Exit: exit, Text: "crosschat: " + text, Failed: true}
	}
	listed := chatrouter.FakeAnswer{JSON: []map[string]any{{
		"schedule_id": 3, "to": "w1", "every": "1h0m0s", "body": "tick  tock", "next": "2030-01-02 03:04:05",
		"last_at": "-", "last_error": "no terminal",
	}}}
	const (
		resolveW1 = `resolve {"args":["w1"]}`
		list      = `schedule {"args":["ls"],"fired":true,"json":true}`
	)
	checkChatVerbs(t, resolved, []chatVerbCase{
		{
			name: "schedule set", args: []string{"schedule", "set", "--every", "2h", "--prompt", "tick", "w1"},
			answers:    map[string]chatrouter.FakeAnswer{"schedule": {JSON: map[string]any{"schedule_id": 3}}},
			wantStdout: "3\n",
			wantAsked: []string{
				resolveW1,
				`schedule {"args":["set"],"chat":"s-1","every":"2h0m0s","json":true,"prompt":"tick","wake":true}`,
			},
		},
		{
			name:     "schedule set with no chat, from no chat",
			args:     []string{"schedule", "set", "--in", "2h", "--prompt", "tick"},
			answers:  map[string]chatrouter.FakeAnswer{"whoami": failed(2, "in no chat")},
			wantCode: 1, wantStderr: "pfm chat schedule set: cannot tell which chat this is; name the chat\n",
			wantAsked: []string{`whoami {"json":true}`},
		},
		{
			name: "schedule set under the floor", args: []string{"schedule", "set", "--every", "30s", "--prompt", "t"},
			wantCode:   2,
			wantStderr: "pfm chat schedule set: --every: interval \"30s\" is too short: minimum 1m\n",
		},
		{
			name: "schedule ls", args: []string{"schedule", "ls"},
			answers: map[string]chatrouter.FakeAnswer{"schedule": listed},
			wantStdout: "ID  CHAT  EVERY   NEXT              LAST  UNSEEN  PROMPT\n" +
				"3   w1    1h0m0s  2030-01-02 03:04  -     -       tick tock\n" +
				"  last fire failed -: no terminal\n",
			wantAsked: []string{list},
		},
		{
			name: "schedule ls --json of none", args: []string{"schedule", "ls", "--json"},
			answers:    map[string]chatrouter.FakeAnswer{"schedule": {JSON: []any{}}},
			wantStdout: "[]\n", wantAsked: []string{list},
		},
		{
			name: "schedule rm", args: []string{"schedule", "rm", "3"},
			answers:    map[string]chatrouter.FakeAnswer{"schedule": {}},
			wantStdout: "removed schedule 3\n", wantAsked: []string{`schedule {"args":["rm","3"]}`},
		},
		{
			name: "schedule rm of no schedule", args: []string{"schedule", "rm", "9"},
			answers: map[string]chatrouter.FakeAnswer{
				"schedule": failed(1, "remove schedule 9: no such schedule"),
			},
			wantCode: 1, wantStderr: "pfm chat schedule rm: no schedule 9\n",
			wantAsked: []string{`schedule {"args":["rm","9"]}`},
		},
		{
			name: "schedule rm of no stored row", args: []string{"schedule", "rm", "pfm:9"},
			wantCode: 1, wantStderr: "pfm chat schedule rm: no schedule 9\n",
		},
	})
}
