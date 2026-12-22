package chatrouter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// FakeCrosschat plays crosschat's MCP server in this process for tests: Serve scripts one
// `{bin} mcp` start onto a deps.FakeRunner, its pipes reaching this server, so the router's own MCP
// client door is what the test drives. Every tool call is recorded and answered by Answer.
type FakeCrosschat struct {
	Answer func(call FakeCall) FakeAnswer
	mu     sync.Mutex
	calls  []FakeCall
}

// FakeCall is one tool call the fake served.
type FakeCall struct {
	Tool string
	// Args is the call's arguments as JSON, keys sorted.
	Args string
	// Verbs reports that the client declared VerbsCapability at initialize.
	Verbs bool
}

// FakeAnswer is the fake's tool result as crosschat serves it: structured content {"exit": Exit,
// "result": JSON} (no result when JSON is nil), Text its text.
type FakeAnswer struct {
	Exit   int
	Text   string
	JSON   any
	Failed bool
	// Bare answers with no structured content at all.
	Bare bool
}

// Serve scripts the next `{bin} mcp` start on runner to reach this fake, serving every tool the
// verb table names.
func (fake *FakeCrosschat) Serve(runner *deps.FakeRunner, bin string) {
	fromClient, clientStdin := io.Pipe()
	clientStdout, toClient := io.Pipe()
	runner.ScriptInteractive([]string{bin, "mcp"}, deps.InteractiveScript{
		Pid: 4343, Stdin: clientStdin, Stdout: clientStdout,
	})
	server := mcp.NewServer(&mcp.Implementation{Name: "crosschat-fake", Version: "0"}, nil)
	for tool := range verbs {
		server.AddTool(&mcp.Tool{Name: tool, InputSchema: map[string]any{"type": "object"}}, fake.answer)
	}
	go func() {
		err := server.Run(context.Background(), &mcp.IOTransport{Reader: fromClient, Writer: toClient})
		// The client closing its end is the session's normal end; anything else reaches the client
		// as a closed pipe, which its call reports.
		_ = toClient.CloseWithError(err)
	}()
}

// Calls is every tool call served so far.
func (fake *FakeCrosschat) Calls() []FakeCall {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]FakeCall(nil), fake.calls...)
}

func (fake *FakeCrosschat) answer(_ context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := map[string]any{}
	if len(request.Params.Arguments) > 0 {
		if err := json.Unmarshal(request.Params.Arguments, &args); err != nil {
			return nil, fmt.Errorf("fake crosschat: arguments of %s: %w", request.Params.Name, err)
		}
	}
	sorted, err := json.Marshal(args)
	if err != nil {
		return nil, fmt.Errorf("fake crosschat: arguments of %s: %w", request.Params.Name, err)
	}
	call := FakeCall{Tool: request.Params.Name, Args: string(sorted)}
	if params := request.Session.InitializeParams(); params != nil && params.Capabilities != nil {
		_, call.Verbs = params.Capabilities.Experimental[VerbsCapability]
	}
	fake.mu.Lock()
	fake.calls = append(fake.calls, call)
	fake.mu.Unlock()
	answer := fake.Answer(call)
	result := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: answer.Text}}, IsError: answer.Failed}
	if !answer.Bare {
		structured := map[string]any{"exit": answer.Exit}
		if answer.JSON != nil {
			structured["result"] = answer.JSON
		}
		result.StructuredContent = structured
	}
	return result, nil
}
