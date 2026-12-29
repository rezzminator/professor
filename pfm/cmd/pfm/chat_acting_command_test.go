package main

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// The verbs that act on a chat print pfm's lines from crosschat's answers, asking it in this order.
func TestActingVerbsAnswerFromCrosschat(t *testing.T) {
	jailTest(t)
	t.Setenv("CHAT_SENDER_SESSION", "")
	resolved := chatrouter.FakeAnswer{JSON: map[string]any{
		"chat_id": "c-1", "session_id": "s-1", "state": "idle", "terminal": "tmux:/run/tmux/cc-seat:%7",
	}}
	failed := func(exit int, text string) chatrouter.FakeAnswer {
		return chatrouter.FakeAnswer{Exit: exit, Text: "crosschat: " + text, Failed: true}
	}
	outcome := func(word string) chatrouter.FakeAnswer {
		return chatrouter.FakeAnswer{JSON: map[string]any{"outcome": word}}
	}
	answered := chatrouter.FakeAnswer{JSON: map[string]any{
		"to": "w1", "outcome": "answered", "answer": "pong", "state": "idle",
	}}
	const (
		resolveW1 = `resolve {"args":["w1"]}`
	)
	checkChatVerbs(t, resolved, []chatVerbCase{
		{
			name: "kill", args: []string{"kill", "w1", "--exit"},
			answers:    map[string]chatrouter.FakeAnswer{"kill": outcome("pending")},
			wantStdout: "killed s-1\tclosing pane %7 on socket cc-seat\n",
			wantAsked:  []string{`kill {"args":["s-1"],"now":true}`, resolveW1},
		},
		{
			name: "kill of nobody", args: []string{"kill", "w1"},
			answers:  map[string]chatrouter.FakeAnswer{"resolve": failed(4, "no chat")},
			wantCode: 4, wantStdout: "w1\tnot-found\n", wantStderr: "pfm chat: no chat named \"w1\"\n",
			wantAsked: []string{resolveW1},
		},
		{
			name: "kill of an ended chat only de-lists it", args: []string{"kill", "w1"},
			answers:    map[string]chatrouter.FakeAnswer{"kill": outcome("hidden")},
			wantStdout: "killed s-1\tde-listed only, no live pane closed\n",
			wantAsked:  []string{`kill {"args":["s-1"],"now":true}`, resolveW1},
		},
		{
			name: "unkill", args: []string{"unkill", "w1"},
			answers:    map[string]chatrouter.FakeAnswer{"unkill": outcome("cleared")},
			wantStdout: "unkilled s-1\n", wantAsked: []string{resolveW1, `unkill {"args":["s-1"]}`},
		},
		{
			name: "unkill of a chat never killed", args: []string{"unkill", "w1"},
			answers:  map[string]chatrouter.FakeAnswer{"unkill": outcome("none")},
			wantCode: 1, wantStderr: "pfm chat unkill: s-1 is not killed; nothing was unkilled\n",
			wantAsked: []string{resolveW1, `unkill {"args":["s-1"]}`},
		},
		{
			name: "end", args: []string{"end", "w1"},
			answers:    map[string]chatrouter.FakeAnswer{"end": outcome("stopped")},
			wantStdout: "ended s-1\n", wantAsked: []string{`end {"args":["s-1"]}`, resolveW1},
		},
		{
			name: "end of an ended chat", args: []string{"end", "w1"},
			answers:  map[string]chatrouter.FakeAnswer{"end": failed(3, "ended")},
			wantCode: 3, wantStderr: "pfm chat end: \"w1\" is not running\n",
			wantAsked: []string{`end {"args":["s-1"]}`, resolveW1},
		},
		{
			name: "name", args: []string{"name", "w1", "Fix", "login"},
			answers:    map[string]chatrouter.FakeAnswer{"name": {}},
			wantStdout: "named s-1 -> Fix login\n",
			wantAsked:  []string{`name {"args":["Fix login"],"chat":"s-1"}`, resolveW1},
		},
		{
			name: "name of two lines", args: []string{"name", "w1", "a\nb"},
			wantCode: 2, wantStderr: "pfm chat name: name must be one non-empty line\n",
		},
		{
			name: "ask", args: []string{"ask", "--timeout", "9", "w1", "-ping"},
			answers: map[string]chatrouter.FakeAnswer{
				"ask": answered, "whoami": {JSON: map[string]any{"session_id": "me-1"}},
			},
			wantStdout: "pong\n",
			wantAsked: []string{
				`ask {"args":["s-1","-ping"],"json":true,"settle":"3","timeout":"9"}`,
				resolveW1,
				`whoami {"json":true}`,
			},
		},
	})
}

// chatVerbCase is one `pfm chat` command line, what crosschat answers its tools and what pfm prints.
type chatVerbCase struct {
	name       string
	args       []string
	answers    map[string]chatrouter.FakeAnswer
	wantCode   int
	wantStdout string
	wantStderr string
	wantAsked  []string
}

// checkChatVerbs runs each command; resolved answers a resolve no case writes.
func checkChatVerbs(t *testing.T, resolved chatrouter.FakeAnswer, cases []chatVerbCase) {
	t.Helper()
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			asked := serveCrosschat(t, func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
				if answer, scripted := test.answers[call.Tool]; scripted {
					return answer
				}
				if call.Tool == "resolve" {
					return resolved
				}
				t.Errorf("crosschat was asked %s %s, which no answer is written for", call.Tool, call.Args)
				return chatrouter.FakeAnswer{Exit: 1, Failed: true}
			})
			var stdout, stderr bytes.Buffer
			code := run(append([]string{"chat"}, test.args...), &stdout, &stderr)
			if code != test.wantCode || stdout.String() != test.wantStdout || stderr.String() != test.wantStderr {
				t.Errorf("code %d, stdout %q, stderr %q; want %d, %q, %q",
					code, stdout.String(), stderr.String(), test.wantCode, test.wantStdout, test.wantStderr)
			}
			want := slices.Clone(test.wantAsked)
			slices.Sort(want)
			if got := asked(); !reflect.DeepEqual(got, want) && len(got)+len(want) > 0 {
				t.Errorf("asked %q, want %q", got, want)
			}
		})
	}
}

// Each verb walks the chat state door on its own outcome, a refused one as an error.
func TestActingVerbsRecordChatStateTransitions(t *testing.T) {
	jailTest(t)
	serveCrosschat(t, func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		switch {
		case call.Tool == "resolve" && strings.Contains(call.Args, "nobody"):
			return chatrouter.FakeAnswer{Exit: 4, Text: "crosschat: no chat", Failed: true}
		case call.Tool == "resolve":
			return chatrouter.FakeAnswer{JSON: map[string]any{
				"chat_id": "c-1", "session_id": "s-1", "engine": "claude", "state": "idle",
			}}
		}
		return chatrouter.FakeAnswer{JSON: map[string]any{"outcome": "cleared"}}
	})
	runtime, err := pfmconfig.LoadRuntime("")
	if err != nil {
		t.Fatal(err)
	}
	_, recorder := obs.Test(t)
	var out, errs bytes.Buffer
	runChatKill([]string{"w1"}, &out, &errs, runtime)
	runChatUnkill([]string{"w1"}, &out, &errs, runtime)
	runChatNameContext(context.Background(), []string{"w1", "Fix"}, &out, &errs, runtime)
	runChatEnd([]string{"w1"}, &out, &errs, runtime)
	runChatKill([]string{"nobody"}, &out, &errs, runtime)
	var got []string
	for _, record := range recorder.Records() {
		if kind, _ := record.Field("kind"); record.Message != "state.transition" || kind != "chat" {
			continue
		}
		next, _ := record.Field("next")
		failure, _ := record.Field(obs.FieldErr)
		got = append(got, fmt.Sprintf("%v %v", next, failure))
	}
	want := []string{
		"killed <nil>", "live <nil>", "renamed <nil>", "ended <nil>", "killed chat kill exited 4",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("chat state path = %q, want %q; stderr %q", got, want, errs.String())
	}
}
