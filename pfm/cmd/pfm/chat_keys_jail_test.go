//go:build jail

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
)

// TestChatKeysRefusesATokenTmuxWouldType guards the silent failure the whole
// verb exists to avoid: tmux types an unrecognised key name as text, so a
// caller who means "press escape" and writes `Esc` puts three letters into the
// composer and is told it worked.
func TestChatKeysRefusesATokenTmuxWouldType(t *testing.T) {
	for _, token := range []string{"Esc", "Return", "ctrl-c", ""} {
		var stdout, stderr bytes.Buffer
		code := run([]string{"chat", "keys", "any-target", token}, &stdout, &stderr)
		if code != 2 {
			t.Fatalf("%q exit=%d, want 2 (stdout=%q stderr=%q)",
				token, code, stdout.String(), stderr.String())
		}
		// The chat keys verb's one sentence, the same the MCP keys tool returns.
		if !strings.Contains(stderr.String(), "is not a tmux key") ||
			!strings.Contains(stderr.String(), "(--literal, MCP literal=true)") {
			t.Fatalf("%q refusal = %q, want the reason and the way to mean it",
				token, stderr.String())
		}
	}
}

// serveNativeAdapter answers each Herdr request on path with table's result for its method; an answer
// "error:{message}" is Herdr refusing it (code pane_not_found) with that message.
func serveNativeAdapter(t *testing.T, path string, table map[string]string, recorded ...chan string) {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
	})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			func() {
				defer func() { _ = conn.Close() }()
				// A client that never writes is cut off when the test ends.
				defer context.AfterFunc(t.Context(), func() { _ = conn.Close() })()
				var request map[string]any
				if err := json.NewDecoder(conn).Decode(&request); err != nil {
					return
				}
				if len(recorded) > 0 && request["method"] == "pane.send_keys" {
					params, _ := request["params"].(map[string]any)
					keys, _ := params["keys"].([]any)
					for _, key := range keys {
						recorded[0] <- fmt.Sprint(key)
					}
				}
				answer := table[fmt.Sprint(request["method"])]
				if message, refused := strings.CutPrefix(answer, "error:"); refused {
					_ = json.NewEncoder(conn).Encode(map[string]any{
						"id": request["id"], "error": map[string]string{"code": "pane_not_found", "message": message},
					})
					return
				}
				_ = json.NewEncoder(conn).Encode(map[string]any{"id": request["id"], "result": json.RawMessage(answer)})
			}()
		}
	}()
}
