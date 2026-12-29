package chatrouter

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/herdr"
)

// FakeCrosschat plays crosschat's MCP server in this process for tests: through Runner every
// `{bin} mcp` start reaches a server of its own, so pfm's own MCP client door is what the test drives.
// Its command line answers the verbs that server refuses, open and switch. Every tool call and every such
// command is recorded and answered by Answer.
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
	// Place is where crosschat was told to start chats: its CROSSCHAT_TMUX_SOCKET or HERDR_SOCKET_PATH as
	// NAME=value, "" when it was started in pfm's own environment.
	Place string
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

// fakeTools are crosschat's request/response verbs, the tools its server lists to a client declaring
// VerbsCapability.
var fakeTools = []string{
	"ask", "branch", "call", "capture", "end", "exit", "find", "history", "keys", "kill", "last", "ls", "name",
	flagNew, "read", "recover", "reload", "resolve", "save", "schedule", "space", "status", "unkill", "whoami",
}

// Runner serves `{bin} mcp` from this fake and hands every other command to rest.
func (fake *FakeCrosschat) Runner(bin string, rest deps.Runner) deps.Runner {
	return fakeRunner{Runner: rest, fake: fake, bin: bin}
}

type fakeRunner struct {
	deps.Runner
	fake *FakeCrosschat
	bin  string
}

func (runner fakeRunner) Start(
	ctx context.Context, argv []string, options deps.StartOptions,
) (deps.Process, error) {
	place := ""
	for _, entry := range options.Env {
		if strings.HasPrefix(entry, envTmuxServer+"=") ||
			place == "" && strings.HasPrefix(entry, herdr.EnvSocket+"=") {
			place = entry
		}
	}
	if len(argv) > 1 && argv[0] == runner.bin && (argv[1] == "open" || argv[1] == "switch") {
		return runner.show(ctx, place, argv, options)
	}
	if len(argv) != 2 || argv[0] != runner.bin || argv[1] != "mcp" {
		return runner.Runner.Start(ctx, argv, options)
	}
	fromClient, clientStdin := io.Pipe()
	clientStdout, toClient := io.Pipe()
	scripted := &deps.FakeRunner{}
	scripted.ScriptInteractive(argv, deps.InteractiveScript{Pid: 4343, Stdin: clientStdin, Stdout: clientStdout})
	answer := func(_ context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return runner.fake.answer(place, request)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "crosschat-fake", Version: "0"}, nil)
	for _, tool := range fakeTools {
		server.AddTool(&mcp.Tool{Name: tool, InputSchema: map[string]any{"type": "object"}}, answer)
	}
	go func() {
		err := server.Run(context.Background(), &mcp.IOTransport{Reader: fromClient, Writer: toClient})
		// The client closing its end is the session's normal end; anything else reaches the client
		// as a closed pipe, which its call reports.
		_ = toClient.CloseWithError(err)
	}()
	return scripted.Start(ctx, argv, options)
}

// fakeExit is the exit of a command the fake played.
type fakeExit int

func (code fakeExit) Error() string { return fmt.Sprintf("exit status %d", int(code)) }

// ExitCode is the code deps.ExitCode reads.
func (code fakeExit) ExitCode() int { return int(code) }

// show plays `{bin} open|switch`: the call as its MCP twin would carry it, the answer's JSON on stdout and its
// text on stderr.
func (runner fakeRunner) show(
	ctx context.Context, place string, argv []string, options deps.StartOptions,
) (deps.Process, error) {
	args, err := readCommand(argv[1:])
	if err != nil {
		return nil, err
	}
	sorted, err := json.Marshal(args)
	if err != nil {
		return nil, fmt.Errorf("fake crosschat: arguments of %s: %w", argv[1], err)
	}
	answer := runner.fake.serve(FakeCall{Tool: argv[1], Args: string(sorted), Place: place})
	if answer.JSON != nil {
		if err := json.NewEncoder(options.Stdout).Encode(answer.JSON); err != nil {
			return nil, fmt.Errorf("fake crosschat: answer %s: %w", argv[1], err)
		}
	}
	if answer.Text != "" {
		fmt.Fprintln(options.Stderr, answer.Text)
	}
	var exit error
	if answer.Exit != 0 {
		exit = fakeExit(answer.Exit)
	}
	scripted := &deps.FakeRunner{}
	scripted.ScriptStart(argv, 4344, exit, nil)
	return scripted.Start(ctx, argv, options)
}

// serve records call and answers it.
func (fake *FakeCrosschat) serve(call FakeCall) FakeAnswer {
	fake.mu.Lock()
	fake.calls = append(fake.calls, call)
	fake.mu.Unlock()
	return fake.Answer(call)
}

// Calls is every tool call and command served so far.
func (fake *FakeCrosschat) Calls() []FakeCall {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]FakeCall(nil), fake.calls...)
}

func (fake *FakeCrosschat) answer(place string, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := map[string]any{}
	if len(request.Params.Arguments) > 0 {
		if err := json.Unmarshal(request.Params.Arguments, &args); err != nil {
			return nil, fmt.Errorf("fake crosschat: arguments of %s: %w", request.Params.Name, err)
		}
	}
	known := verbFlags(request.Params.Name)
	for flag := range args {
		if _, listed := known[flag]; !listed && flag != keyArgs {
			return nil, fmt.Errorf("fake crosschat: %s takes no --%s", request.Params.Name, flag)
		}
	}
	sorted, err := json.Marshal(args)
	if err != nil {
		return nil, fmt.Errorf("fake crosschat: arguments of %s: %w", request.Params.Name, err)
	}
	call := FakeCall{Tool: request.Params.Name, Args: string(sorted), Place: place}
	if params := request.Session.InitializeParams(); params != nil && params.Capabilities != nil {
		_, call.Verbs = params.Capabilities.Experimental[VerbsCapability]
	}
	answer := fake.serve(call)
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
