//go:build jail

package mockengine

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// A listening app server hosts the session of the screen attached to it: a client of the socket reads the
// thread, prompts it before anything was typed and names it, and the screen ends with the session's code.
func TestCodexListeningAppServerHostsItsScreensThread(t *testing.T) {
	fix := newFixture(t)
	socket := filepath.Join(testjail.ShortRoot(t), "crosschat-1.sock")
	fix.write(Scenario{
		SessionID: fixtureSession,
		Pane: PaneShapes{
			Busy:      "Working",
			Compacted: "Compacted",
		},
		Steps: []Step{{Type: StepTurn, Reply: "violet"}},
	})
	server := fix.startTUI("codex", []string{"app-server", "--listen", "unix://" + socket}, nil)
	var client *websocket.Conn
	testwait.Until(t, "the app server to answer", func() (bool, string) {
		connection, _, err := websocket.Dial(context.Background(), "ws://localhost/", &websocket.DialOptions{
			HTTPClient: &http.Client{Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return new(net.Dialer).DialContext(ctx, "unix", socket)
				},
			}},
		})
		if err != nil {
			return false, err.Error() + " stderr=" + server.stderr.String()
		}
		client = connection
		return true, ""
	})
	defer func() { _ = client.CloseNow() }()
	call := func(request, want string) {
		t.Helper()
		if err := client.Write(context.Background(), websocket.MessageText, []byte(request)); err != nil {
			t.Fatalf("write %s: %v", request, err)
		}
		_, got, err := client.Read(context.Background())
		if err != nil || string(got) != want {
			t.Fatalf("%s answered %s (%v), want %s", request, got, err, want)
		}
	}
	call(`{"id":1,"method":"thread/loaded/list","params":{}}`, `{"id":1,"jsonrpc":"2.0","result":{"data":[]}}`)

	screen := fix.startTUI("codex", []string{"--remote", "unix://" + socket}, nil)
	// The socket is the value of --remote, never a prompt.
	if frame := screen.see("›"); strings.Contains(frame, "unix://") {
		t.Fatalf("the screen prompted itself with its socket:\n%s", frame)
	}
	call(`{"id":2,"method":"thread/loaded/list","params":{}}`,
		`{"id":2,"jsonrpc":"2.0","result":{"data":["`+fixtureSession+`"]}}`)
	call(`{"id":3,"method":"turn/start","params":{"threadId":"elsewhere","input":[{"type":"text","text":"x"}]}}`,
		`{"error":{"code":-32602,"message":"thread not found: elsewhere"},"id":3,"jsonrpc":"2.0"}`)
	call(`{"id":4,"method":"turn/start","params":{"threadId":"`+fixtureSession+
		`","input":[{"type":"text","text":"from outside"}]}}`, `{"id":4,"jsonrpc":"2.0","result":{}}`)
	screen.see("> from outside", "⏺ violet")
	call(`{"id":5,"method":"thread/name/set","params":{"threadId":"`+fixtureSession+`","name":"indigo"}}`,
		`{"id":5,"jsonrpc":"2.0","result":{}}`)
	screen.see("indigo · ")
	call(`{"id":6,"method":"thread/turns/list","params":{"threadId":"`+fixtureSession+`"}}`,
		`{"error":{"code":-32601,"message":"unknown method thread/turns/list"},"id":6,"jsonrpc":"2.0"}`)
	screen.quit()
}
