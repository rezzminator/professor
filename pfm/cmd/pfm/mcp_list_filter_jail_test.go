//go:build jail

package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/mcpserv"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// TestMCPListProjectFilterIsASubstringNotAQuery is the F4 regression:
// ls's "project" input used to be handed to scanRequest.Query, which
// only seeds the interactive picker's search box (ui.Snapshot.InitialQuery)
// and never filters anything — every row came back regardless of what the
// caller asked for. The fix applies input.Project itself, case-insensitively,
// as a substring filter over each row's Project OR its CWD.
func TestMCPListProjectFilterIsASubstringNotAQuery(t *testing.T) {
	root := jailTest(t)
	serveChatsIn(t, root, "alpha-project", "beta-project")

	output := callChatTool[mcpserv.LSOutput](t, "ls", mcpserv.LSInput{All: true, Project: "ALPHA"})
	if output.Matched != 1 || output.Count != 1 {
		t.Fatalf("filtered list = %+v, want exactly the alpha row", output)
	}
	if !strings.Contains(output.Rows[0].Dir, "alpha-project") {
		t.Fatalf("filtered row = %+v, want the alpha-project chat", output.Rows[0])
	}
	if output.Filter != "ALPHA" {
		t.Fatalf("output.Filter = %q, want the echoed caller input %q", output.Filter, "ALPHA")
	}

	// The unfiltered call is the control: both rows come back when no filter
	// is given, proving the narrowing above came from the filter and not
	// from some other difference between the two fixtures.
	unfiltered := callChatTool[mcpserv.LSOutput](t, "ls", mcpserv.LSInput{All: true})
	if unfiltered.Matched != 2 {
		t.Fatalf("unfiltered matched = %d, want 2", unfiltered.Matched)
	}
}

// TestMCPListLimitReportsFullMatchedCountAndTruncated is the F5 regression:
// ls had no Limit input at all, so a large killed history (hundreds of
// rows) always answered in full. The fix caps Rows at Limit (default 200, max
// 1000) while Matched keeps the full count the view and filter selected, and
// Truncated says outright that Count < Matched.
func TestMCPListLimitReportsFullMatchedCountAndTruncated(t *testing.T) {
	root := jailTest(t)
	serveChatsIn(t, root, "one-project", "two-project", "three-project")

	output := callChatTool[mcpserv.LSOutput](t, "ls", mcpserv.LSInput{All: true, Limit: 1})
	if output.Matched != 3 {
		t.Fatalf("output.Matched = %d, want 3 (the full match count regardless of Limit)", output.Matched)
	}
	if output.Count != 1 || len(output.Rows) != 1 {
		t.Fatalf("output.Count = %d len(Rows)=%d, want 1 (Limit applied)", output.Count, len(output.Rows))
	}
	if !output.Truncated {
		t.Fatal("output.Truncated = false, want true when Count < Matched")
	}

	full := callChatTool[mcpserv.LSOutput](t, "ls", mcpserv.LSInput{All: true, Limit: 3})
	if full.Truncated {
		t.Fatal("output.Truncated = true when Limit covers every matched row")
	}
}

// serveChatsIn answers crosschat's ls with one idle chat in a folder per project.
func serveChatsIn(t *testing.T, root string, projects ...string) {
	t.Helper()
	serveCrosschat(t, func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		rows := []any{}
		for _, project := range projects {
			if !strings.Contains(call.Args, `"killed"`) {
				rows = append(rows, map[string]any{
					"name": project, "session_id": project, "engine": "claude", "state": "idle",
					"directory": filepath.Join(root, "work", project),
				})
			}
		}
		return chatrouter.FakeAnswer{JSON: map[string]any{"chats": rows}}
	})
}

// A chat's MCP server keeps the chat's working directory, often a worktree
// removed while the chat runs on; ls must still answer, since its scope is the
// caller's repo, never the server's own directory.
func TestMCPListAnswersFromARemovedWorkingDirectory(t *testing.T) {
	root := jailTest(t)
	serveChatsIn(t, root, "alpha-project")
	removed := filepath.Join(t.TempDir(), "worktree")
	if err := os.Mkdir(removed, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(removed)
	if err := os.Remove(removed); err != nil {
		t.Fatal(err)
	}
	output := callChatTool[mcpserv.LSOutput](t, "ls", mcpserv.LSInput{All: true})
	if output.Matched != 1 {
		t.Fatalf("ls from a removed working directory = %+v, want the one chat", output)
	}
}

// callChatTool drives one tool of the production MCP surface — mcpRuntime over
// the jailed runtime, the bridge `pfm mcp serve --stdio` serves — through an in-memory
// protocol session, and decodes its structured answer.
func callChatTool[T any](t *testing.T, name string, arguments any) T {
	t.Helper()
	resolved, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	service, err := mcpserv.NewConfigured("test", io.Discard, mcpRuntime(commandRuntime{Paths: resolved}, true))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })
	ctx, cancel := context.WithCancel(testwait.Context(t))
	defer cancel()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := service.Server().Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "pfm-test", Version: "test"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })
	result, err := clientSession.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if result.IsError {
		t.Fatalf("%s returned tool error: %s", name, toolResultText(result))
	}
	content, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var output T
	if err := json.Unmarshal(content, &output); err != nil {
		t.Fatalf("%s structured output %s: %v", name, content, err)
	}
	return output
}
