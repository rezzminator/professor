package chatrouter

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// A ledger that cannot be written costs a warning, never the call.
func TestCallOutlivesALedgerThatFails(t *testing.T) {
	verbs, _ := over(t, nil, FakeAnswer{JSON: map[string]any{"to": "w1", "delivery": "delivered"}})
	var warnings strings.Builder
	verbs.Warnings = &warnings
	verbs.Env.(*paths.MapEnv).Values[pfmcall.SenderSessionEnv] = "s-1"
	kept := ""
	verbs.Record = func(_ context.Context, event fleetdb.CommsEvent) error {
		kept = event.Target
		return errors.New("disk full")
	}
	got, err := verbs.Call(context.Background(), chat.CallRequest{Target: "w1", Message: "hi"}, chat.CallSender{})
	if err != nil || got.Code != 0 || kept != "w1" || warnings.String() != "pfm: comms ledger: disk full\n" {
		t.Fatalf("Call = %+v, %v, kept for %q, warned %q", got, err, kept, warnings.String())
	}
}

func TestCallIsSignedOrRefused(t *testing.T) {
	delivered := FakeAnswer{JSON: map[string]any{"to": "w1", "delivery": "delivered"}}
	unknown := FakeAnswer{Exit: 4, Text: `crosschat: no chat matches "x"`, Failed: true}
	nobody := FakeAnswer{Exit: 2, Text: "crosschat: this process runs inside no chat crosschat knows", Failed: true}
	ok := FakeAnswer{}
	message := chat.CallRequest{Target: "w1", Message: "hi"}
	const (
		plain  = `call {"args":["w1","hi"],"json":true}`
		whoami = `whoami {"json":true}`
	)
	self := FakeAnswer{JSON: map[string]any{"chat_id": "c9", "session_id": "s-9"}}
	sent := pfmcall.Result{Status: "delivered", Message: "delivered to w1"}
	unsigned := pfmcall.RefuseUnsigned()
	for _, test := range []struct {
		name      string
		request   chat.CallRequest
		sender    chat.CallSender
		stated    string // CHAT_SENDER_SESSION
		label     string // CHAT_SENDER_LABEL
		answers   []FakeAnswer
		want      chat.CallResult
		wantErr   string
		wantAsked []string
		wantKept  []fleetdb.CommsEvent // nil: judged by whether the call was taken
	}{
		{
			name: "from the chat this process runs in", request: message,
			answers: []FakeAnswer{self, delivered}, want: sent, wantAsked: []string{whoami, plain},
			wantKept: []fleetdb.CommsEvent{{Kind: "call", SenderUUID: "s-9", Target: "w1", Message: "hi"}},
		},
		{
			name: "from a named chat", request: message,
			answers: []FakeAnswer{
				{JSON: map[string]any{"session_id": "s-9", "name": "builder"}}, delivered,
			}, want: sent, wantAsked: []string{whoami, plain},
			wantKept: []fleetdb.CommsEvent{
				{Kind: "call", SenderUUID: "s-9", SenderLabel: "builder", Target: "w1", Message: "hi"},
			},
		},
		{
			name: "from a chat whose name is made up", request: message,
			answers: []FakeAnswer{
				{JSON: map[string]any{"session_id": "s-9", "name": "app-1a2b", "unnamed": true}}, delivered,
			}, want: sent, wantAsked: []string{whoami, plain},
			wantKept: []fleetdb.CommsEvent{{Kind: "call", SenderUUID: "s-9", Target: "w1", Message: "hi"}},
		},
		{
			name: "from a stated session", request: message, stated: "s-1",
			answers: []FakeAnswer{delivered}, want: sent,
			wantKept:  []fleetdb.CommsEvent{{Kind: "call", SenderUUID: "s-1", Target: "w1", Message: "hi"}},
			wantAsked: []string{`call {"args":["w1","hi"],"from":"s-1","json":true}`},
		},
		{
			name: "from a stated session and label", request: message, stated: "s-1", label: "builder",
			answers: []FakeAnswer{delivered}, want: sent,
			wantKept: []fleetdb.CommsEvent{
				{Kind: "call", SenderUUID: "s-1", SenderLabel: "builder", Target: "w1", Message: "hi"},
			},
			wantAsked: []string{`call {"args":["w1","hi"],"from":"s-1","json":true}`},
		},
		{
			name: "from a stated old name", request: message, stated: "old",
			answers: []FakeAnswer{delivered}, want: sent,
			wantAsked: []string{`call {"args":["w1","hi"],"from":"s-old","json":true}`},
		},
		{
			name: "from another machine", request: message, sender: chat.CallSender{ReplyVia: "mac:planner"},
			answers: []FakeAnswer{delivered}, want: sent,
			wantAsked: []string{`call {"args":["--reply-via","mac:planner","w1","hi"],"json":true}`},
			wantKept:  []fleetdb.CommsEvent{{Kind: "call", SenderLabel: "mac:planner", Target: "w1", Message: "hi"}},
		},
		{
			name: "everything", stated: "s-1", answers: []FakeAnswer{delivered}, want: sent,
			request:   chat.CallRequest{Target: "w1", Message: "--hi", ForceNow: true, Then: []string{"go on", "wrap up"}},
			wantAsked: []string{`call {"args":["--","w1","--hi"],"force-now":true,"from":"s-1","json":true,"then":["go on","wrap up"]}`},
		},
		{
			name: "queued says why", request: message, stated: "s-1",
			answers:   []FakeAnswer{{JSON: map[string]any{"to": "w1", "delivery": "queued", "reason": "it is not running"}}},
			want:      pfmcall.Result{Status: "queued", Message: "queued to w1: it is not running"},
			wantAsked: []string{`call {"args":["w1","hi"],"from":"s-1","json":true}`},
		},
		{
			name: "nobody", request: message, answers: []FakeAnswer{nobody, ok}, want: unsigned,
			wantAsked: []string{whoami, `resolve {"args":["w1"]}`},
		},
		{
			name: "nobody to an unknown chat", request: message, answers: []FakeAnswer{nobody, unknown},
			wantErr: `no chat named "w1"`, wantAsked: []string{whoami, `resolve {"args":["w1"]}`},
		},
		{
			name: "nobody, sent all the same", request: message,
			sender: chat.CallSender{AllowUnsigned: true}, answers: []FakeAnswer{nobody, delivered},
			want:      pfmcall.Result{Status: "delivered", Message: "delivered to w1", Unsigned: true},
			wantAsked: []string{whoami, plain},
		},
		{
			name: "a sender that could not be looked up", request: message,
			answers: []FakeAnswer{{Exit: 1, Text: "crosschat: database is locked", Failed: true}},
			wantErr: "find the sending chat: database is locked", wantAsked: []string{whoami},
		},
		{
			name: "a sender crosschat does not know", request: message, stated: "s-1",
			answers: []FakeAnswer{unknown, ok},
			wantErr: `the sending chat s-1 is unknown to crosschat`,
			wantAsked: []string{
				`call {"args":["w1","hi"],"from":"s-1","json":true}`, `resolve {"args":["w1"]}`,
			},
		},
		{
			name: "an unknown chat", request: message, stated: "s-1",
			answers: []FakeAnswer{unknown, unknown}, wantErr: `no chat named "w1"`,
			wantAsked: []string{
				`call {"args":["w1","hi"],"from":"s-1","json":true}`, `resolve {"args":["w1"]}`,
			},
		},
		{
			name: "compact", request: chat.CallRequest{Target: "w1", Message: " /compact now"},
			want: unfit(t, " /compact now"), wantAsked: []string{},
		},
		{
			name: "an empty message", request: chat.CallRequest{Target: "w1"},
			want: unfit(t, ""), wantAsked: []string{},
		},
		{
			name: "a steer that compacts", request: chat.CallRequest{Target: "w1", Message: "hi", Then: []string{"ok", "/compact"}},
			want: unfit(t, "hi", "ok", "/compact"), wantAsked: []string{},
		},
		{
			name: "an empty steer", request: chat.CallRequest{Target: "w1", Message: "hi", Then: []string{" "}},
			want: unfit(t, "hi", " "), wantAsked: []string{},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			verbs, fake := over(t, nil, test.answers...)
			verbs.Env.(*paths.MapEnv).Values[pfmcall.SenderSessionEnv] = test.stated
			verbs.Env.(*paths.MapEnv).Values[pfmcall.SenderLabelEnv] = test.label
			var kept []fleetdb.CommsEvent
			verbs.Record = func(_ context.Context, event fleetdb.CommsEvent) error {
				if event.AtNS == 0 {
					t.Error("the message was kept with no time")
				}
				event.AtNS = 0
				kept = append(kept, event)
				return nil
			}
			got, err := verbs.Call(context.Background(), test.request, test.sender)
			taken := err == nil && got.Code == 0
			if taken != (len(kept) == 1) || test.wantKept != nil && !reflect.DeepEqual(kept, test.wantKept) {
				t.Errorf("kept %+v of a call taken %v, want %+v", kept, taken, test.wantKept)
			}
			if !reflect.DeepEqual(got, test.want) || errText(err) != test.wantErr ||
				!reflect.DeepEqual(asked(t, fake), test.wantAsked) {
				t.Fatalf("Call = %+v, %q, asked %q\nwant %+v, %q, asked %q",
					got, errText(err), asked(t, fake), test.want, test.wantErr, test.wantAsked)
			}
		})
	}
}

// unfit is pfm's refusal of a message crosschat would have taken.
func unfit(t *testing.T, message string, then ...string) chat.CallResult {
	t.Helper()
	refusal, refused := pfmcall.RefuseMessage(message, then)
	if !refused || refusal.Code != 6 {
		t.Fatalf("RefuseMessage(%q, %q) = %+v, %v; want a refusal of code 6", message, then, refusal, refused)
	}
	return refusal
}
