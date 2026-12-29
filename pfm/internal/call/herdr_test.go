package call

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

type nativeRequest struct {
	ID     string         `json:"id"`
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

type nativeSocket struct {
	path     string
	mu       sync.Mutex
	requests []nativeRequest
	// title is what an OpenCode running in the fixture's pane shows; "" runs none.
	title string
	// unidentified is a pane pane.list names without its tab; "" lists all whole.
	unidentified string
}

func (socket *nativeSocket) show(title string) {
	socket.mu.Lock()
	defer socket.mu.Unlock()
	socket.title = title
}

// ownership answers the reads that prove a pane's owner.
func (socket *nativeSocket) ownership(request nativeRequest) (any, bool) {
	socket.mu.Lock()
	defer socket.mu.Unlock()
	reply, ok := nativeOwnershipReply(request)
	if !ok || socket.title == "" {
		return reply, ok
	}
	if request.Method == "pane.list" {
		list := reply.(map[string]any)
		pane := list["panes"].([]any)[0].(map[string]any)
		pane["agent"], pane["terminal_title"] = "opencode", socket.title
		switch socket.unidentified {
		case "":
		case pane["pane_id"]:
			pane["tab_id"] = ""
		default:
			list["panes"] = append(list["panes"].([]any), map[string]any{"pane_id": socket.unidentified})
		}
	} else {
		reply.(map[string]any)["process_info"].(map[string]any)["foreground_processes"] = []any{
			map[string]any{"pid": 42, "name": "opencode"},
		}
	}
	return reply, ok
}

func newNativeSocket(t *testing.T, respond func(nativeRequest) (any, string)) *nativeSocket {
	t.Helper()
	root, err := os.MkdirTemp(paths.TempRoot(), "call-herdr-")
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(root, "s"))
	if err != nil {
		_ = os.RemoveAll(root)
		t.Fatal(err)
	}
	socket := &nativeSocket{path: filepath.Join(root, "s")}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			func() {
				defer func() {
					if err := conn.Close(); err != nil {
						t.Errorf("close Herdr fixture connection: %v", err)
					}
				}()
				var request nativeRequest
				if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&request); err != nil {
					t.Errorf("decode Herdr request: %v", err)
					return
				}
				var result any
				refusal := ""
				if proof, ok := socket.ownership(request); ok {
					result = proof
				} else {
					socket.mu.Lock()
					socket.requests = append(socket.requests, request)
					socket.mu.Unlock()
					result, refusal = respond(request)
				}
				envelope := map[string]any{"id": request.ID, "result": result}
				if refusal != "" {
					delete(envelope, "result")
					envelope["error"] = map[string]string{"code": refusal, "message": "native refusal " + refusal}
				}
				if err := json.NewEncoder(conn).Encode(envelope); err != nil {
					t.Errorf("reply to Herdr request: %v", err)
				}
			}()
		}
	}()
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Errorf("close Herdr listener: %v", err)
		}
		<-done
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("remove Herdr fixture: %v", err)
		}
	})
	return socket
}

func nativeOwnershipReply(request nativeRequest) (any, bool) {
	switch request.Method {
	case "pane.list":
		return map[string]any{
			"type": "pane_list",
			"panes": []any{
				map[string]any{
					"pane_id":      "w1:p2",
					"workspace_id": "w1",
					"tab_id":       "w1:t1",
					"terminal_id":  "w1:p2",
					"focused":      true,
				},
			},
		}, true
	case "pane.process_info":
		return map[string]any{
			"type":         "pane_process_info",
			"process_info": map[string]any{"pane_id": "w1:p2", "shell_pid": 41},
		}, true
	default:
		return nil, false
	}
}

func (socket *nativeSocket) calls() []nativeRequest {
	socket.mu.Lock()
	defer socket.mu.Unlock()
	return append([]nativeRequest(nil), socket.requests...)
}

func nativeAgent(kind, state string) map[string]any {
	return map[string]any{
		"type":  kind,
		"agent": map[string]any{"pane_id": "w1:p2", "terminal_id": "w1:p2", "agent": "claude", "agent_status": state},
	}
}

func nativePaneRead(request nativeRequest, text string) map[string]any {
	// A real native Claude composer is bounded; preserve multiline boxes verbatim.
	if strings.HasPrefix(text, "❯") && !strings.Contains(text, "\n") {
		text = "────────\n" + text + "\n────────"
	}
	return map[string]any{"type": "pane_read", "read": map[string]any{
		"pane_id": request.Params["pane_id"], "text": text, "truncated": false, "format": request.Params["format"],
	}}
}

// nativeEngine is an engine whose Herdr pane at target has a durable owner.
func nativeEngine(t *testing.T, target Target) *Engine {
	t.Helper()
	seedNativeOwner(t, target)
	return newTestEngine(t, Dependencies{})
}

// TestHerdrCaptureScreen: a Herdr pane is read once, visible frame only, and a
// reply that is not a screen of that pane is an error, never an empty one.
func TestHerdrCaptureScreen(t *testing.T) {
	for _, test := range []struct {
		name          string
		text          any
		kind          string
		readPane      string
		truncated     any // nil reads false
		omitTruncated bool
		want          string
		bad           bool
	}{
		{name: "screen", text: "first\nsecond\n", kind: "pane_read", want: "first\nsecond\n"},
		{name: "empty", text: "", kind: "pane_read"},
		{name: "null", text: nil, kind: "pane_read", bad: true},
		{name: "wrong-type", text: 7, kind: "pane_read", bad: true},
		{name: "wrong-result", text: "tail", kind: "surprise", bad: true},
		{name: "another pane", text: "tail", kind: "pane_read", readPane: "w1:p9", bad: true},
		{name: "no-truncated", text: "tail", kind: "pane_read", want: "tail", omitTruncated: true},
		{name: "text-truncated", text: "tail", kind: "pane_read", want: "tail", truncated: "yes"},
	} {
		t.Run(test.name, func(t *testing.T) {
			socket := newNativeSocket(t, func(nativeRequest) (any, string) {
				read := map[string]any{
					"pane_id": cmp.Or(
						test.readPane,
						"w1:p2",
					),
					"workspace_id": "w1",
					"text":         test.text,
					"truncated":    false,
				}
				if test.truncated != nil {
					read["truncated"] = test.truncated
				}
				if test.omitTruncated {
					delete(read, "truncated")
				}
				return map[string]any{"type": test.kind, "read": read}, ""
			})
			target := Target{Backend: "herdr", SocketPath: socket.path, Pane: "w1:p2", Engine: "cc"}
			text, err := nativeEngine(t, target).CaptureScreen(context.Background(), target)
			if test.bad {
				if err == nil {
					t.Fatalf("malformed native capture read as success: %q", text)
				}
				return
			}
			if err != nil || text != test.want {
				t.Fatalf("capture = %q, %v; want %q", text, err, test.want)
			}
			calls := socket.calls()
			if len(calls) != 1 || calls[0].Method != "pane.read" || calls[0].Params["source"] != "visible" ||
				calls[0].Params["pane_id"] != target.Pane || calls[0].Params["lines"] != float64(herdrRecentLines) {
				t.Fatalf("capture request=%+v", calls)
			}
		})
	}
}
