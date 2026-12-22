// Package chatrouter hands pfm's chat verbs and chat MCP tools to crosschat when the chat.router
// switch says crosschat; with the switch at pfm (the default) nothing here runs.
//
// Entry points:
//   - Pick (this file): the switch (PFM_CHAT_ROUTER over chat.router) and crosschat's binary
//     (CROSSCHAT_BIN, else chat.crosschat_bin, else crosschat on PATH).
//   - Router.Ask (this file): the one MCP client door: `crosschat mcp` over stdio, one tool call.
//   - Router.Run (this file): the command line door, for what MCP cannot carry (an attach, a stream).
//
// Both doors hand crosschat's exit 4 (no such chat) and 9 (no terminal it drives) back to pfm,
// crosschat's output dropped.
//
// request.go: RequestFor and Request.Argv, the one mapping of a parsed verb to crosschat's tool call.
// rules.go: the verb table (which pfm flags and positionals crosschat expresses, under which keys)
// and ParseVerb, a pfm chat verb's arguments read by its rule.
// fill.go: the keys of new (pfm's resolved launch), call, ask and schedule.
// launch.go: ResolveLaunch, `chat new`'s pfm-only inputs resolved by pfm's own doors into crosschat's terms.
// command.go: Command, a pfm chat command line run through crosschat, printed in pfm's shapes.
// shapes.go: crosschat's JSON read into pfm's own shapes (ls rows, last, call result, schedule).
// verbs.go: Verbs, the decorator around the MCP server's typed chat verbs.
// fake.go: FakeCrosschat, crosschat's MCP server played in-process behind deps.FakeRunner for tests.
package chatrouter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

// The environment variables that override the switch and the binary for one command.
const (
	EnvRouter = "PFM_CHAT_ROUTER"
	EnvBin    = "CROSSCHAT_BIN"
)

// VerbsCapability is the experimental client capability that makes crosschat's MCP server list every
// request/response verb as a tool, beside the tools it lists to a model.
const VerbsCapability = "crosschat/verbs"

// The crosschat exit codes that hand the command back to pfm: no such chat, and a verb that needs a
// terminal crosschat does not drive.
const (
	codeNoSuchChat = 4
	codeNoTerminal = 9
)

// Router reaches crosschat: Bin through Runner.
type Router struct {
	Bin    string
	Runner deps.Runner
}

// Pick reads the switch: on false is pfm's own code; on true carries the crosschat binary found.
// A switch at crosschat with no binary found is an error naming both fixes, never pfm's code.
func Pick(getenv func(string) string, chat pfmconfig.ChatConfig, runner deps.Runner) (Router, bool, error) {
	router := chat.Router
	if override := getenv(EnvRouter); override != "" {
		router = override
	}
	switch router {
	case "", pfmconfig.DefaultChatRouter:
		return Router{}, false, nil
	case pfmconfig.ChatRouterCrosschat:
	default:
		return Router{}, false, fmt.Errorf("chat router %q is neither %s nor %s",
			router, pfmconfig.DefaultChatRouter, pfmconfig.ChatRouterCrosschat)
	}
	bin := getenv(EnvBin)
	if bin == "" {
		bin = chat.CrosschatBin
	}
	if bin == "" {
		bin = "crosschat"
	}
	found, err := runner.LookPath(bin)
	if err != nil {
		return Router{}, false, fmt.Errorf(
			"chat router is crosschat but no crosschat binary was found (%v): set %s or chat.crosschat_bin "+
				"to it, or set the router back to pfm (%s=pfm or chat.router \"pfm\")", err, EnvBin, EnvRouter)
	}
	return Router{Bin: found, Runner: runner}, true, nil
}

// fallsThrough reports whether crosschat's exit code hands the command to pfm's own code.
func fallsThrough(code int) bool { return code == codeNoSuchChat || code == codeNoTerminal }

// Answer is one crosschat tool result.
type Answer struct {
	Exit int
	// Text is what crosschat's command line prints for the verb; Failed (the result's isError) makes
	// it the error line.
	Text   string
	Failed bool
	// JSON is the structured content's result: the verb's own JSON (nil when it has none).
	JSON json.RawMessage
}

// Ask calls request's tool on `crosschat mcp`, declaring VerbsCapability; fellThrough is exit 4 or
// 9, the answer dropped.
func (router Router) Ask(ctx context.Context, request Request) (answer Answer, fellThrough bool, err error) {
	var errs bytes.Buffer
	process, err := router.Runner.Start(ctx, []string{router.Bin, "mcp"},
		deps.StartOptions{StdinPipe: true, StdoutPipe: true, Stderr: &errs, WaitDelay: serverExitWait})
	if err != nil {
		return Answer{}, false, fmt.Errorf("start %s mcp: %w", router.Bin, err)
	}
	answer, err = callTool(ctx, process, request)
	if err != nil {
		if killErr := process.Kill(); killErr != nil {
			err = errors.Join(err, fmt.Errorf("stop %s mcp: %w", router.Bin, killErr))
		}
		_ = process.Wait() // reaped only; the call's own error is the answer
		if tail := strings.TrimSpace(errs.String()); tail != "" {
			err = fmt.Errorf("%w (crosschat: %s)", err, tail)
		}
		return Answer{}, false, fmt.Errorf("crosschat tool %s: %w", request.Tool, err)
	}
	// The server's exit after its client closed says nothing about an answer already read.
	_ = process.Wait()
	if fallsThrough(answer.Exit) {
		return Answer{}, true, nil
	}
	return answer, false, nil
}

// serverExitWait bounds how long Wait holds `crosschat mcp`'s pipes once it exited, so a child of
// the server still holding them never hangs an answered call.
const serverExitWait = 5 * time.Second

// callTool is one MCP session over process's stdio: initialize, the tool call, close.
func callTool(ctx context.Context, process deps.Process, request Request) (Answer, error) {
	stdin, err := process.StdinPipe()
	if err != nil {
		return Answer{}, fmt.Errorf("stdin: %w", err)
	}
	stdout, err := process.StdoutPipe()
	if err != nil {
		return Answer{}, fmt.Errorf("stdout: %w", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "pfm-chat-router", Version: "1"}, &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{Experimental: map[string]any{VerbsCapability: map[string]any{}}},
	})
	session, err := client.Connect(ctx, &mcp.IOTransport{Reader: stdout, Writer: stdin}, nil)
	if err != nil {
		return Answer{}, fmt.Errorf("initialize: %w", err)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: request.Tool, Arguments: request.Args})
	if closeErr := session.Close(); err == nil && closeErr != nil {
		return Answer{}, fmt.Errorf("close: %w", closeErr)
	}
	if err != nil {
		return Answer{}, err
	}
	return readAnswer(result)
}

// readAnswer reads a tool result: its text, and its structured content, which must carry exit.
func readAnswer(result *mcp.CallToolResult) (Answer, error) {
	answer := Answer{Failed: result.IsError}
	var text strings.Builder
	for _, content := range result.Content {
		if part, ok := content.(*mcp.TextContent); ok {
			text.WriteString(part.Text)
		}
	}
	answer.Text = text.String()
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		return Answer{}, fmt.Errorf("read structured content: %w", err)
	}
	var exit struct {
		Exit   *int            `json:"exit"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &exit); err != nil || exit.Exit == nil {
		return Answer{}, fmt.Errorf("answered without an exit code in its structured content (%s): %s",
			raw, answer.Text)
	}
	answer.Exit, answer.JSON = *exit.Exit, exit.Result
	return answer, nil
}

// Run runs request as crosschat's command line, its stdio passed through: a verb MCP cannot carry
// (an attach hands this terminal over, a stream follows). Its stdout goes out as it comes; stderr is
// held, so a fall-through drops it (an attach or stream that fails before printing anything).
func (router Router) Run(
	ctx context.Context, request Request, stdin io.Reader, stdout, stderr io.Writer,
) (code int, fellThrough bool, err error) {
	var held bytes.Buffer
	argv := append([]string{router.Bin}, request.Argv()...)
	process, err := router.Runner.Start(ctx, argv, deps.StartOptions{Stdin: stdin, Stdout: stdout, Stderr: &held})
	if err != nil {
		return 1, false, fmt.Errorf("start crosschat %s: %w", router.Bin, err)
	}
	if waitErr := process.Wait(); waitErr != nil {
		if code = deps.ExitCode(waitErr); code < 0 {
			return 1, false, fmt.Errorf("crosschat %s: %w", router.Bin, waitErr)
		}
	}
	if fallsThrough(code) {
		return code, true, nil
	}
	if _, err := stderr.Write(held.Bytes()); err != nil {
		return 1, false, fmt.Errorf("write crosschat errors: %w", err)
	}
	return code, false, nil
}
