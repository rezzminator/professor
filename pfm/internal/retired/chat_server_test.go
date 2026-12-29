package retired

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A chat that holds an older pfm's chat server is answered at once, whatever tool it calls: the server it starts
// from the installed pfm completes the handshake, and each call says where the tools went.
func TestChatServerAnswersEveryCallAtOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	var stderr bytes.Buffer
	ended := make(chan int, 1)
	go func() { ended <- serveChatServer(ctx, serverSide, "1.2.3", &stderr) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "chat", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"call", "ls", "a tool no pfm had"} {
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: map[string]any{"to": "x"}})
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		text, ok := result.Content[0].(*mcp.TextContent)
		if !result.IsError || !ok || text.Text != "pfm no longer serves chat tools, and this call did nothing. "+
			"Use crosschat's tool instead (in Claude Code mcp__plugin_crosschat_crosschat__{name}), or `pfm chat` in a "+
			"shell. This old server leaves when the chat is restarted." {
			t.Errorf("%s answered error=%t %q", tool, result.IsError, result.Content[0])
		}
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	if code := <-ended; code != 0 || stderr.Len() != 0 {
		t.Fatalf("the server ended with %d, stderr %q; want 0 and nothing once its chat is gone", code, stderr.String())
	}
}

// Only the exact command line older pfms wrote starts it; any other `pfm mcp` is an unknown command.
func TestChatServerCommandLine(t *testing.T) {
	for line, want := range map[string]bool{
		"mcp serve --stdio --family chat":       true,
		"mcp serve --stdio --family chat extra": false,
		"mcp serve --stdio --family":            false,
		"mcp serve":                             false,
		"mcp":                                   false,
		"":                                      false,
	} {
		if got := isChatServer(strings.Fields(line)); got != want {
			t.Errorf("isChatServer(%q) = %t, want %t", line, got, want)
		}
	}
}
