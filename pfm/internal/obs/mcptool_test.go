package obs

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// toolInput is the shape the chat tools share: a target plus a body the log
// must never carry.
type toolInput struct {
	Target  string   `json:"target"`
	Message string   `json:"message"`
	Then    []string `json:"then,omitempty"`
}

type toolOutput struct {
	Status string `json:"status"`
}

// connectInProcess serves server over an in-memory transport and returns a
// connected client session; both close with t.
func connectInProcess(t *testing.T, server *mcp.Server) *mcp.ClientSession {
	t.Helper()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(context.Background(), serverTransport, nil)
	must(t, err)
	t.Cleanup(func() {
		if err := serverSession.Close(); err != nil {
			t.Errorf("close server session: %v", err)
		}
	})
	client := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "test"}, nil)
	session, err := client.Connect(context.Background(), clientTransport, nil)
	must(t, err)
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Errorf("close client session: %v", err)
		}
	})
	return session
}

// callTool serves one tool wrapped by Tool and calls it once; calls share the
// returned session, and ctx's recorder holds what they logged.
func callTool[In, Out any](
	t *testing.T, ctx context.Context, name string, args map[string]any,
	handler func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error),
) (*mcp.ClientSession, *mcp.CallToolResult, error) {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "test"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: name}, Tool(name, handler))
	session := connectInProcess(t, server)
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	return session, result, err
}

// answer is a handler returning these, recording the input in seen when set.
func answer[Out any](seen *toolInput, out Out, err error) func(
	context.Context, *mcp.CallToolRequest, toolInput,
) (*mcp.CallToolResult, Out, error) {
	return func(_ context.Context, _ *mcp.CallToolRequest, input toolInput) (*mcp.CallToolResult, Out, error) {
		if seen != nil {
			*seen = input
		}
		return nil, out, err
	}
}

// One mcp.call record: name, target, argument shape, result size, never a value.
func TestToolRecordsNameTargetArgumentShapeResultShapeAndDurationNeverAValue(t *testing.T) {
	ctx, recorder := Test(t)
	var seen toolInput
	const body = "Bearer sk-PROMPTSECRET body"
	_, result, err := callTool(t, ctx, "call",
		map[string]any{"target": "cc-3", "message": body, "then": []string{"/next"}},
		answer(&seen, toolOutput{Status: "delivered"}, nil))
	if err != nil || result.IsError || seen.Message != body {
		t.Fatalf("call = %v, %v; handler saw %+v, want the input unchanged", result, err, seen)
	}
	wantRecord(t, onlyRecord(t, recorder), "mcp.call", slog.LevelInfo, fields{
		FieldComp: "mcp", "op": "call", "kind": "tool", "tool": "call", "target": "cc-3",
		"args": "target:4,message:27,then:9", "bytes": float64(len(`{"status":"delivered"}`)), FieldDur: logged,
	})
	noSecrets(t, recorder.Raw(), "PROMPTSECRET", "delivered", "/next")
}

// A failed handler is ERROR with its text capped and no result size; its typed
// output survives beside the error; a JSON-RPC error stays a protocol error.
func TestToolRecordsAHandlerErrorAtErrorLevelCappedAtTheFieldLimit(t *testing.T) {
	args := map[string]any{"target": "gone", "message": ""}
	ctx, recorder := Test(t)
	long := strings.Repeat("e", MaxValueBytes+100)
	_, result, err := callTool(t, ctx, "last", args, answer[any](nil, nil, errors.New(long)))
	if err != nil || !result.IsError || result.StructuredContent != nil {
		t.Fatalf("handler error = %+v, %v; want a tool error without structured content", result, err)
	}
	record := onlyRecord(t, recorder)
	wantRecord(t, record, "mcp.call", slog.LevelError, fields{"args": "target:4,message:0,then:4", "bytes": nil})
	if got, _ := record.Field(FieldErr); got != long[:MaxValueBytes]+"…(truncated 100 bytes)" {
		t.Fatalf("err was not cut at the cap: %v", got)
	}

	ctx, recorder = Test(t)
	_, result, err = callTool(t, ctx, "keys", args,
		answer(nil, toolOutput{Status: "dead"}, errors.New("send failed")))
	if err != nil || !result.IsError || len(result.Content) != 1 {
		t.Fatalf("call = %+v, %v", result, err)
	}
	if content, ok := result.Content[0].(*mcp.TextContent); !ok || content.Text != "send failed" {
		t.Fatalf("content = %+v", result.Content)
	}
	if encoded, err := json.Marshal(result.StructuredContent); err != nil || string(encoded) != `{"status":"dead"}` {
		t.Fatalf("structuredContent = %s, %v", encoded, err)
	}
	wantRecord(t, onlyRecord(t, recorder), "mcp.call", slog.LevelError,
		fields{FieldErr: "send failed", "bytes": nil})

	ctx, recorder = Test(t)
	protocol := &jsonrpc.Error{Code: -32000, Message: "protocol failed"}
	_, result, err = callTool(t, ctx, "keys", args, answer(nil, toolOutput{Status: "dead"}, error(protocol)))
	if err == nil || result != nil {
		t.Fatalf("call = %+v, %v; want protocol error without result", result, err)
	}
	wantRecord(t, onlyRecord(t, recorder), "mcp.call", slog.LevelError,
		fields{FieldErr: protocol.Error(), "bytes": nil})
}

func TestToolWarnsWhenTheResultItselfIsAnError(t *testing.T) {
	ctx, recorder := Test(t)
	if _, _, err := callTool(t, ctx, "status", map[string]any{"target": "cc-9", "ask": true},
		func(context.Context, *mcp.CallToolRequest, map[string]any) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "dead"}}}, nil, nil
		}); err != nil {
		t.Fatal(err)
	}
	wantRecord(t, onlyRecord(t, recorder), "mcp.call", slog.LevelWarn,
		fields{"args": "ask:4,target:4", "target": "cc-9", FieldErr: "tool result IsError"})
}

// A panicking handler must not kill the process serving every chat: it is a
// tool error and an ERROR record, and the server takes the next call.
func TestToolRecoversAPanicIntoAnErrorRecordAndSurvives(t *testing.T) {
	ctx, recorder := Test(t)
	session, result, err := callTool(t, ctx, "chat_boom", map[string]any{"target": "cc-3", "message": "hi"},
		func(context.Context, *mcp.CallToolRequest, toolInput) (*mcp.CallToolResult, toolOutput, error) {
			var nilInput *toolInput
			return nil, toolOutput{}, errors.New(nilInput.Target) // nil pointer deref panic
		})
	if err != nil || result == nil || !result.IsError {
		t.Fatalf("a panicking handler = %+v, %v; want a tool error", result, err)
	}
	record := onlyRecord(t, recorder)
	wantRecord(t, record, "mcp.call", slog.LevelError, fields{"tool": "chat_boom"})
	got, _ := record.Field(FieldErr)
	if text, _ := got.(string); !strings.Contains(text, "chat_boom") || !strings.Contains(text, "nil pointer") {
		t.Fatalf("panic record err = %q, want it to name the tool and the panic", text)
	}
	if _, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "chat_boom", Arguments: map[string]any{"target": "cc-4", "message": "still alive"},
	}); err != nil {
		t.Fatalf("the server did not survive the panic: %v", err)
	}
}

// save's target is a FILE PATH: it never lands in the target field `pfm log
// --chat` filters on, only its size in args.
func TestToolNeverRecordsChatSaveTargetAsAChat(t *testing.T) {
	ctx, recorder := Test(t)
	const path = "./notes/private-session-2026.md"
	if _, _, err := callTool(t, ctx, "save", map[string]any{"target": path, "message": ""},
		answer(nil, toolOutput{Status: "saved"}, nil)); err != nil {
		t.Fatal(err)
	}
	wantRecord(t, onlyRecord(t, recorder), "mcp.call", slog.LevelInfo,
		fields{"target": nil, "args": "target:" + strconv.Itoa(len(path)) + ",message:0,then:4"})
	noSecrets(t, recorder.Raw(), "private-session")
}

func TestArgumentShapeCoversStructsPointersMapsAndScalars(t *testing.T) {
	type nested struct {
		Chat  string `json:"chat"`
		Count int    `json:"count,omitempty"`
		skip  bool
	}
	for _, tc := range []struct {
		name  string
		value any
		want  string
	}{
		{"struct with tags", nested{Chat: "cc-1", Count: 12, skip: true}, "chat:4,count:2"},
		{"pointer to struct", &nested{Chat: "x"}, "chat:1,count:1"},
		{"nil pointer", (*nested)(nil), ""},
		{"map sorted by key", map[string]any{"b": "two", "a": 1}, "a:1,b:3"},
		{"scalar", "just a string", "bytes:13"},
		{"nil", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := argumentShape(tc.value); got != tc.want {
				t.Fatalf("argumentShape(%v) = %q, want %q", tc.value, got, tc.want)
			}
		})
	}
	if got := targetOf(nested{Chat: "cc-1"}); got != "cc-1" {
		t.Fatalf("targetOf found %q through Chat, want cc-1", got)
	}
	if got := targetOf(map[string]any{"target": "m"}); got != "m" {
		t.Fatalf("targetOf on a map = %q, want m", got)
	}
	if got := targetOf(42); got != "" {
		t.Fatalf("targetOf on a scalar = %q, want empty", got)
	}
}
