package herdr

import (
	"context"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func TestPresenceAsksEachHerdrSocketOnceForAllSeats(t *testing.T) {
	fake := healthyHerdr(t)
	clients := map[string]Client{"1": {Pane: "w6:p2", Terminal: "term_a", Socket: fake.path}}
	tmux := &fakeTmux{stored: map[string]string{
		"/t/cc-1|s1": storedWith(clients), "/t/cc-2|s2": storedWith(clients), "/t/cc-3|s3": storedWith(clients),
	}}
	seats := []Seat{
		{
			SocketPath: "/t/cc-1",
			Session:    "s1",
		},
		{SocketPath: "/t/cc-2", Session: "s2"},
		{SocketPath: "/t/cc-3", Session: "s3"},
	}
	probe := probeFor(tmux, true, nil)
	asked, answer := make(chan struct{}, len(seats)), make(chan struct{})
	probe.Tmux = func(ctx context.Context, socketPath string, args ...string) (string, error) {
		if args[0] == "show-options" {
			asked <- struct{}{}
			<-answer
		}
		return tmux.run(ctx, socketPath, args...)
	}
	done := make(chan struct{})
	go func() { defer close(done); probe.Presence(context.Background(), seats) }()
	for range seats {
		testwait.Receive(t, "every seat's tmux server asked while none has answered", asked)
	}
	close(answer)
	testwait.Receive(t, "Presence answered", done)
	for _, method := range []string{"pane.list", "agent.list", "workspace.list"} {
		if got := fake.count(method); got != 1 {
			t.Errorf("%s requests for 3 seats on one Herdr socket = %d, want 1", method, got)
		}
	}
}
