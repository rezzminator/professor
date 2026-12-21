package chatrouter

import (
	"bytes"
	"context"
	"io"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/link"
)

func TestCommandRunPrintsCrosschatsAnswerWherePfmWould(t *testing.T) {
	for _, test := range []struct {
		name        string
		answer      FakeAnswer
		wantCode    int
		wantHandled bool
		wantStdout  string
		wantStderr  string
	}{
		{
			name: "answered", answer: FakeAnswer{Text: "w1: named builder"}, wantHandled: true,
			wantStdout: "w1: named builder\n",
		},
		{
			name: "refused", answer: FakeAnswer{Exit: 3, Text: "crosschat: w1 is not running\n", Failed: true},
			wantCode: 3, wantHandled: true, wantStderr: "crosschat: w1 is not running\n",
		},
		{name: "no such chat", answer: FakeAnswer{Exit: 4, Text: "crosschat: no chat w1", Failed: true}},
		{
			name: "no exit", answer: FakeAnswer{Text: "odd", Bare: true}, wantCode: 1, wantHandled: true,
			wantStderr: "pfm chat name: crosschat tool name: answered without an exit code in its structured " +
				"content (null): odd\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			runner, fake := newFakeRunner(test.answer)
			var stdout, stderr bytes.Buffer
			command := Command{Stdout: &stdout, Stderr: &stderr}
			parsed, ok := ParseVerb("name", []string{"w1", "builder"})
			request, mapped := RequestFor(parsed, Inputs{})
			if !ok || !mapped {
				t.Fatalf("name w1 builder kept in pfm")
			}
			code, handled := command.run(context.Background(), Router{Bin: "/bin/cc", Runner: runner}, parsed, request)
			if code != test.wantCode || handled != test.wantHandled || stdout.String() != test.wantStdout ||
				stderr.String() != test.wantStderr {
				t.Fatalf("run = %d handled %v stdout %q stderr %q, want %d handled %v stdout %q stderr %q",
					code, handled, stdout.String(), stderr.String(),
					test.wantCode, test.wantHandled, test.wantStdout, test.wantStderr)
			}
			if calls := fake.Calls(); len(calls) != 1 || calls[0].Args != `{"args":["builder"],"chat":"w1"}` {
				t.Fatalf("calls = %+v, want one name {\"args\":[\"builder\"],\"chat\":\"w1\"}", calls)
			}
		})
	}
}

func TestCommandListKeepsLinkRowsWhenCrosschatFails(t *testing.T) {
	runner, _ := newFakeRunner(FakeAnswer{Exit: 1, Text: "crosschat: store locked", Failed: true})
	var stdout, stderr bytes.Buffer
	command := Command{
		Runtime: pfmconfig.Runtime{Config: pfmconfig.Config{LinkConfig: pfmconfig.LinkConfig{Self: "here"}}},
		Stdout:  &stdout, Stderr: &stderr,
		Remote: func(context.Context, bool, string) []link.Outcome[link.Listing] {
			return []link.Outcome[link.Listing]{{Link: "box", Value: link.Listing{Chats: []link.Chat{
				{Machine: "box", Name: "w2", Session: "s2", State: "idle"},
			}}}}
		},
		Print: func(io.Writer, []link.Chat, bool) { t.Fatalf("--json printed rows as text") },
	}
	parsed := Parsed{Verb: "ls", Flags: map[string][]string{flagAll: {"true"}, flagJSON: {"true"}}}
	code, handled := command.list(context.Background(), Router{Bin: "/bin/cc", Runner: runner}, parsed)
	want := `{"chats":[{"machine":"box","name":"w2","session":"s2","state":"idle"}],` +
		`"failures":[{"machine":"here","error":"here: crosschat ls exited 1: crosschat: store locked"}]}` + "\n"
	if code != 1 || !handled || stdout.String() != want || stderr.String() != "" {
		t.Fatalf("list = %d handled %v stdout %q stderr %q, want 1 handled true stdout %q", code, handled,
			stdout.String(), stderr.String(), want)
	}
}
