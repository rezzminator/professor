package chat

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// A `claude --resume` run in a Herdr pane, the line Herdr's restore types,
// rebinds its session's native seat only when that seat's supervisor is gone:
// a session with no native seat, or with a live one, births as it did before.
// The session's transcript exists, as the restored `claude --resume` needs it:
// a dead seat without one lists nowhere, so nothing would rebind.
func TestResumeRestoredSeatTakesOnlyADeadSeat(t *testing.T) {
	const session = "6fafd8a7-5059-4288-bf58-23e60c5fdb88"
	for _, test := range []struct {
		name, state, wantStderr string
		alive, handled          bool
		outside                 bool // no Herdr pane holds the caller, its server running
		code                    int
	}{
		{name: "a session with no native seat births"},
		{name: "a live supervisor keeps its seat", state: "live", alive: true},
		{
			name: "a dead supervisor's seat is rebound", state: "lost", handled: true, code: 1,
			wantStderr: "pfm chat open: account 1: {home}/.cc/1 does not exist — run pfm install\n",
		},
		{
			name: "a live-recorded seat with a dead supervisor is rebound", state: "live", handled: true, code: 1,
			wantStderr: "pfm chat open: account 1: {home}/.cc/1 does not exist — run pfm install\n",
		},
		{
			name: "a restore outside every Herdr pane is refused", state: "lost", outside: true, handled: true, code: 1,
			wantStderr: "pfm chat open: a restore must run inside the Herdr pane that is to hold the chat, " +
				"and this process was not proved to be in one: " +
				"ERROR: this process is not inside a pfm chat: no live tmux pane or Herdr pane holds it\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			seedClaudeChat(t, testjail.Fleet(t), session)
			var mutex sync.Mutex
			var asked []string
			socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
				mutex.Lock()
				asked = append(asked, req.Method)
				mutex.Unlock()
				if test.outside && req.Method == "ping" {
					return map[string]any{"type": "pong", "protocol": 22, "version": "fixture"}, ""
				}
				if value, code, ok := nativeChatProof(req, "w6:p3"); ok {
					return value, code
				}
				return nil, "unexpected_method"
			})
			runtime, db, seat := nativeChatSeat(t, socket, "lost")
			runtime.Config = config.Config{}
			if test.state == "" {
				if err := db.DeleteSeat(context.Background(), seat.SeatID); err != nil {
					t.Fatal(err)
				}
			} else {
				nativeChatHost(t, db, seat, test.alive)
			}
			if test.outside {
				t.Setenv("HERDR_SOCKET_PATH", socket)
			}
			var stdout, stderr bytes.Buffer
			handled, code := ResumeRestoredSeat(context.Background(), session, &stdout, &stderr, runtime)
			// The rebound open is OpenRestoredID's: this fixture has no account, which it names first.
			got := strings.ReplaceAll(stderr.String(), runtime.Paths.Home, "{home}")
			if handled != test.handled || code != test.code || got != test.wantStderr {
				t.Fatalf("ResumeRestoredSeat(%s) = handled %v, code %d, stderr %q; want %v, %d, %q",
					session, handled, code, got, test.handled, test.code, test.wantStderr)
			}
			mutex.Lock()
			defer mutex.Unlock()
			// The refusal follows the placement's server ping and asks Herdr nothing else.
			if test.outside && !slices.Equal(asked, []string{"ping"}) {
				t.Fatalf("refused restore asked Herdr %q, want only the placement's ping", asked)
			}
		})
	}
}
