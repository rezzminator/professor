package mcpserv

import (
	"context"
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

// pfmCallEngine is pfm's own call engine, recording whether a call reached it.
type pfmCallEngine struct {
	fakeUnsignedCaller
	reached *[]string
}

func (engine pfmCallEngine) Call(_ context.Context, request pfmcall.Request) (pfmcall.Result, error) {
	*engine.reached = append(*engine.reached, request.Target)
	return pfmcall.Result{Status: "delivered", Code: 0, Message: "pfm delivered"}, nil
}

// A local call goes to the call route first (the chat router); what the route handles never reaches
// pfm's call engine, a refusal becomes the receipt, and an unhandled call, an unsigned caller or a
// self target is pfm's.
func TestChatCallAsksTheCallRouteBeforePfm(t *testing.T) {
	routed := pfmcall.Result{Status: "delivered", Code: 0, Message: "crosschat delivered"}
	for _, test := range []struct {
		name        string
		target      string
		handled     bool
		err         error
		want        CallDelivery
		wantRouted  []string
		wantReached []string
		unsigned    bool // the caller's identity did not bind
	}{
		{
			name: "handled", target: "w1", handled: true,
			want:       CallDelivery{Status: "delivered", Message: "crosschat delivered"},
			wantRouted: []string{"w1|s-caller"},
		},
		{
			name: "refused", target: "w1", handled: true,
			err:        pfmcall.Refusal{Status: pfmcall.StatusNotFound, Code: 4, Message: "no chat w1"},
			want:       CallDelivery{Status: pfmcall.StatusNotFound, Code: 4, Message: "no chat w1"},
			wantRouted: []string{"w1|s-caller"},
		},
		{
			name: "fell through", target: "w1",
			want:        CallDelivery{Status: "delivered", Message: "pfm delivered"},
			wantRouted:  []string{"w1|s-caller"},
			wantReached: []string{"w1"},
		},
		{
			name: "unsigned", target: "w1", handled: true, unsigned: true,
			want:        CallDelivery{Status: "delivered", Message: "pfm delivered"},
			wantReached: []string{"w1"},
		},
		{
			name: "self", target: "self", handled: true,
			want:        CallDelivery{Status: "delivered", Message: "pfm delivered"},
			wantReached: []string{"self"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var asked, reached []string
			service := &Service{backend: &backend{callRoute: func(
				_ context.Context, request chat.CallRequest, caller string,
			) (chat.CallResult, bool, error) {
				asked = append(asked, request.Target+"|"+caller)
				return routed, test.handled, test.err
			}}}
			caller := callerIdentity{valid: !test.unsigned, present: true, identity: resolve.Identity{ID: "s-caller"}}
			got, err := service.callOne(
				context.Background(), pfmCallEngine{reached: &reached}, caller, test.target,
				CallInput{Message: "hello"},
			)
			if err != nil || got != test.want {
				t.Fatalf("callOne(%q) = %+v, %v; want %+v, nil", test.target, got, err, test.want)
			}
			if !reflect.DeepEqual(asked, test.wantRouted) || !reflect.DeepEqual(reached, test.wantReached) {
				t.Fatalf(
					"route asked %q, pfm reached %q; want %q, %q",
					asked,
					reached,
					test.wantRouted,
					test.wantReached,
				)
			}
		})
	}
}
