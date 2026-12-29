package chatrouter

import (
	"cmp"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Ask reads each outcome crosschat ends on, records a delivered message, and sends nothing unsigned.
func TestAskReadsEveryOutcome(t *testing.T) {
	turn := func(exit int, outcome, answer, problem string) FakeAnswer {
		return FakeAnswer{Exit: exit, Failed: exit != 0, JSON: map[string]any{
			"to": "w1", "outcome": outcome, "answer": answer, "error": problem, "state": "idle",
		}}
	}
	const sent = `ask {"args":["s-1","hi"],"json":true,"settle":"3","timeout":"9"}`
	for _, test := range []struct {
		name     string
		sender   chat.CallSender
		nobody   bool // the process states no sender and runs in no chat
		answer   FakeAnswer
		asked    []string
		answered string
		later    bool
		is       error
		code     int
		message  string
		records  int
		sent     string // "" = the plain call
	}{
		{name: "answered", answer: turn(0, "answered", "yes", ""), answered: "yes", records: 1},
		{
			name: "superseded", answer: turn(7, "superseded", "yes", ""),
			answered: "yes", later: true, records: 1,
		},
		{
			name: "timed out", answer: turn(5, "timeout", "", ""),
			is: headless.ErrAwaitTimeout, message: headless.ErrAwaitTimeout.Error(), records: 1,
		},
		{
			name: "undelivered", answer: turn(6, "undelivered", "", "composer busy"),
			code: 6, message: "not delivered to w1: composer busy",
		},
		{
			name: "turn error without an answer", answer: turn(8, "turn_error", "", "overloaded"),
			message: "w1: the turn failed: overloaded", records: 1,
		},
		{
			name: "ended during the wait", answer: turn(3, "ended", "", ""),
			code: 3, message: "w1 ended before it answered", records: 1,
		},
		{
			name: "not running", answer: FakeAnswer{Exit: 3, Failed: true, Text: "crosschat: ended"},
			code: 3, message: `"w1" is not running`,
		},
		{
			name: "from another machine", sender: chat.CallSender{ReplyVia: "mac:planner"},
			answer: turn(0, "answered", "yes", ""), answered: "yes", records: 1,
			sent: `ask {"args":["--reply-via","mac:planner","s-1","hi"],"json":true,"settle":"3","timeout":"9"}`,
		},
		{
			name: "from nobody", nobody: true, code: 6, message: "unsigned",
			answer: FakeAnswer{Exit: 2, Text: "crosschat: this process runs inside no chat crosschat knows", Failed: true},
			sent:   `whoami {"json":true}`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			answers := []FakeAnswer{resolvedAs("idle", ""), test.answer}
			want := []string{`resolve {"args":["w1"]}`, cmp.Or(test.sent, sent)}
			verbs, fake := over(t, acting(t), answers...)
			if !test.nobody {
				verbs.Env.(*paths.MapEnv).Values[pfmcall.SenderSessionEnv] = "me-1"
			}
			records, signer := 0, "me-1"
			if test.sender.ReplyVia != "" {
				signer = "" // a remote sender is no chat of this machine
			}
			verbs.Record = func(_ context.Context, event fleetdb.CommsEvent) error {
				records++
				if event.Target != "w1" || event.Message != "hi" || event.SenderUUID != signer {
					t.Errorf("recorded %+v", event)
				}
				return nil
			}
			got, err := verbs.Ask(context.Background(),
				AskRequest{Target: "w1", Message: "hi", Timeout: 9, Settle: 3}, test.sender)
			_, code, message := refused(err)
			if test.nobody && strings.Contains(message, "--allow-unsigned") {
				message = "unsigned"
			}
			if got.Answer != test.answered || got.Superseded != test.later || code != test.code ||
				message != test.message || (test.is != nil && !errors.Is(err, test.is)) || records != test.records {
				t.Errorf("turn %+v, code %d, %q, %d records; want %+v", got, code, message, records, test)
			}
			if asked := asked(t, fake); !reflect.DeepEqual(asked, want) {
				t.Errorf("asked %q, want %q", asked, want)
			}
		})
	}
}
