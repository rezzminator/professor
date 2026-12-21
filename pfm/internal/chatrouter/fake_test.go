package chatrouter

import (
	"context"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// newFakeRunner is a runner whose next `/bin/cc mcp` start reaches a fake crosschat answering answer.
func newFakeRunner(answer FakeAnswer) (*deps.FakeRunner, *FakeCrosschat) {
	runner := &deps.FakeRunner{}
	fake := &FakeCrosschat{Answer: func(FakeCall) FakeAnswer { return answer }}
	fake.Serve(runner, "/bin/cc")
	return runner, fake
}

func TestFakeCrosschatServesOnlyTheVerbTable(t *testing.T) {
	runner, fake := newFakeRunner(FakeAnswer{Text: "never"})
	_, fell, err := Router{Bin: "/bin/cc", Runner: runner}.Ask(context.Background(),
		Request{Tool: "modal", Args: map[string]any{"chat": "w1"}})
	got := ""
	if err != nil {
		got = err.Error()
	}
	if want := `crosschat tool modal: calling "tools/call": unknown tool "modal"`; got != want || fell {
		t.Fatalf("Ask(modal) fell %v err %q, want err %q", fell, got, want)
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Fatalf("calls = %+v, want none: modal is no crosschat tool", calls)
	}
}
