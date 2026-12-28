package retired

import (
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// chatServerAnswer is what a call of a retired chat tool gets: the model goes on with it in the same turn.
const chatServerAnswer = "pfm no longer serves chat tools, and this call did nothing. Use crosschat's tool " +
	"instead (in Claude Code mcp__plugin_crosschat_crosschat__{name}), or `pfm chat` in a shell. " +
	"This old server leaves when the chat is restarted."

// isChatServer reports the command line of the stdio chat server an older pfm gave its chats. A chat started
// then holds that server for life, and the server starts the installed pfm with these arguments once an install
// replaced its own; refused, it would keep asking a daemon that is gone, each call waiting out its retry window.
func isChatServer(args []string) bool {
	return slices.Equal(args, []string{"mcp", "serve", "--stdio", "--family", "chat"})
}

// RunChatServer serves on this process's own streams when args are that command line; held is false for any other.
// shortcut: goes, with its call, once no chat started by a pfm before 0.105.0 can still run.
func RunChatServer(args []string, version string, stderr io.Writer) (code int, held bool) {
	if !isChatServer(args) {
		return 0, false
	}
	return serveChatServer(context.Background(), &mcp.StdioTransport{}, version, stderr), true
}

// serveChatServer serves such a chat until it ends: no tool is listed, and every call answers at once where
// the tools went.
func serveChatServer(ctx context.Context, transport mcp.Transport, version string, stderr io.Writer) int {
	server := mcp.NewServer(&mcp.Implementation{Name: "chat-professor", Version: version}, nil)
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			if method != "tools/call" {
				return next(ctx, method, request)
			}
			return &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.Content{&mcp.TextContent{Text: chatServerAnswer}},
			}, nil
		}
	})
	if err := server.Run(ctx, transport); err != nil {
		fmt.Fprintf(stderr, "pfm mcp: %v\n", err)
		return 1
	}
	return 0
}
