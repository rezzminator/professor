package call

import (
	"context"
	"testing"
)

func TestHerdrSendLiteral(t *testing.T) {
	for _, test := range []struct {
		name, ack string
		bad       bool
	}{
		{name: "acknowledged", ack: "ok"},
		{name: "malformed acknowledgement", ack: "pane_info", bad: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			socket := newNativeSocket(t, func(nativeRequest) (any, string) {
				return map[string]any{"type": test.ack}, ""
			})
			target := Target{Backend: "herdr", SocketPath: socket.path, Pane: "w1:p2"}
			err := nativeEngine(t, target).SendLiteral(context.Background(), target, "literal\ntext")
			if (err != nil) != test.bad {
				t.Fatalf("SendLiteral = %v, want error %t", err, test.bad)
			}
			calls := socket.calls()
			if len(calls) != 1 || calls[0].Method != "pane.send_text" || calls[0].Params["text"] != "literal\ntext" ||
				calls[0].Params["pane_id"] != target.Pane {
				t.Fatalf("requests=%+v", calls)
			}
		})
	}
}
