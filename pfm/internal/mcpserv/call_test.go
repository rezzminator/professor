package mcpserv

import (
	"context"
	"errors"
	"reflect"
	"testing"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/resolve"
)

// A call naming no target — blanks included — is refused before any engine
// is built, never sent to an empty name.
func TestChatCallRefusesWithoutTarget(t *testing.T) {
	for _, input := range []CallInput{
		{Message: "body"},
		{Target: "  ", Targets: []string{"", " "}, Message: "body"},
	} {
		_, _, err := (&Service{}).chatCall(context.Background(), nil, input)
		if err == nil || err.Error() != "call needs a target or targets" {
			t.Fatalf("%+v: err=%v, want the missing-target refusal", input, err)
		}
	}
}

// A local call reaches the verb layer signed by the request's own caller, a self target included; one
// whose caller did not bind is signed by nobody, but on the stdio server, whose process is the caller's.
func TestChatCallHandsTheVerbLayerItsSender(t *testing.T) {
	delivered := pfmcall.Result{Status: "delivered", Message: "delivered to w1"}
	signed := chat.CallSender{Session: "s-caller"}
	for _, test := range []struct {
		name     string
		target   string
		unbound  bool // the caller's identity did not bind
		ambient  bool
		err      error
		want     CallDelivery
		wantErr  string
		wantCall []fakeCall
	}{
		{
			name: "signed", target: "w1", want: CallDelivery{Status: "delivered", Message: "delivered to w1"},
			wantCall: []fakeCall{{"w1", signed}},
		},
		{
			name: "self", target: "self", want: CallDelivery{Status: "delivered", Message: "delivered to w1"},
			wantCall: []fakeCall{{"self", signed}},
		},
		{
			name: "refused", target: "w1", err: pfmcall.UnknownChat("w1"),
			want:     CallDelivery{Status: "not_found", Code: 4, Message: `no chat named "w1"`},
			wantCall: []fakeCall{{"w1", signed}},
		},
		{
			name: "broken crosschat", target: "w1", err: errors.New("crosschat is not usable"),
			wantErr: "crosschat is not usable", wantCall: []fakeCall{{"w1", signed}},
		},
		{
			name: "daemon with no caller", target: "w1", unbound: true,
			want:     CallDelivery{Status: "delivered", Message: "delivered to w1"},
			wantCall: []fakeCall{{"w1", chat.CallSender{}}},
		},
		{
			name: "stdio with no caller", target: "w1", unbound: true, ambient: true,
			want:     CallDelivery{Status: "delivered", Message: "delivered to w1"},
			wantCall: []fakeCall{{"w1", chat.CallSender{Ambient: true}}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			verbs := &fakeChatVerbs{err: test.err}
			if test.err == nil {
				verbs.called = delivered
			}
			service := &Service{backend: &backend{chat: verbs, allowAmbientIdentity: test.ambient}}
			caller := callerIdentity{valid: !test.unbound, present: true, identity: resolve.Identity{ID: "s-caller"}}
			got, err := service.callOne(context.Background(), caller, test.target, CallInput{Message: "hello"})
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if gotErr != test.wantErr || got != test.want || !reflect.DeepEqual(verbs.calls, test.wantCall) {
				t.Fatalf("callOne(%q) = %+v, %q, calls %+v; want %+v, %q, %+v",
					test.target, got, gotErr, verbs.calls, test.want, test.wantErr, test.wantCall)
			}
		})
	}
}
