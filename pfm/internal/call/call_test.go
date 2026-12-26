package call

import (
	"context"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/resolve"
)

func TestSenderUsesNativeHerdrSenderCapture(t *testing.T) {
	socket := newNativeSocket(t, func(request nativeRequest) (any, string) {
		return nativePaneRead(request, "🥇 │ 🔖 NativeSender │ status\n────────\n❯ \n────────"), ""
	})
	seedNativeOwner(t, Target{Backend: "herdr", SocketPath: socket.path, Pane: "w1:p2", Engine: "cc"})
	engine := newTestEngine(t, Dependencies{
		Tmux: &fakeTmux{capture: "🥇 │ 🔖 WrongTmuxSender │ status\n❯ "},
		Identifier: fakeIdentifier{identity: resolve.Identity{
			Backend: "herdr", SocketPath: socket.path, Pane: "w1:p2", Session: "sender-native", Engine: "cc",
		}},
	})
	if got := engine.OutgoingSender(context.Background()).Label; got != "NativeSender" {
		t.Fatalf("Herdr sender label = %q, want NativeSender", got)
	}
}
