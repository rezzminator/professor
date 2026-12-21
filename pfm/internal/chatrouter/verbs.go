package chatrouter

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chat"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/mcpserv"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Verbs decorates the MCP server's typed chat verbs: with the switch on, Last, Capture, Keys and
// Call ask crosschat and fill pfm's own types; crosschat's exit 4 or 9, a request crosschat's form
// cannot express, and every other verb (status, ls, exit, inspect, the call ladder) run the wrapped
// pfm code.
type Verbs struct {
	mcpserv.ChatVerbs
	// Route reads the switch at each call, so a config change needs no server restart.
	Route func() (Router, bool, error)
}

// NewVerbs is wrapped behind the switch read at each call from PFM_CHAT_ROUTER over a freshly read
// config; a config that fails to read is warned about and the one loaded at start decides.
func NewVerbs(wrapped mcpserv.ChatVerbs, runtime pfmconfig.Runtime, runner deps.Runner, warnings io.Writer) Verbs {
	return Verbs{ChatVerbs: wrapped, Route: func() (Router, bool, error) {
		fresh, err := runtime.Reload()
		if err != nil {
			fmt.Fprintf(warnings, "pfm: chat router: re-read config: %v; the config loaded at start decides\n", err)
			fresh = runtime
		}
		return Pick(paths.OSEnv{}.Get, fresh.Config.Chat, runner)
	}}
}

// ask calls one crosschat tool: handled false is pfm's own code to run (switch off, a word crosschat
// would read differently, or a fall-through); an exit outside ok is a refusal (chat.Refusal for 2, 3
// and 4) or an error.
func (verbs Verbs) ask(ctx context.Context, tool string, args map[string]any, ok ...int) (Answer, bool, error) {
	router, on, err := verbs.Route()
	if err != nil {
		return Answer{}, true, err
	}
	if !on || !crosses(args, false) {
		return Answer{}, false, nil
	}
	answer, fellThrough, err := router.Ask(ctx, Request{Tool: tool, Args: args})
	if err != nil {
		return Answer{}, true, err
	}
	if fellThrough {
		return Answer{}, false, nil
	}
	if answer.Exit != 0 && !slices.Contains(ok, answer.Exit) {
		return Answer{}, true, crosschatRefusal(answer.Exit, answer.Text)
	}
	return answer, true, nil
}

// crosschatRefusal is crosschat's failing exit as pfm's refusal of the same code, its last line the message.
func crosschatRefusal(code int, text string) error {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	message := strings.TrimPrefix(lines[len(lines)-1], "crosschat: ")
	if refused, ok := pfmcall.ExitRefusal(code, message); ok {
		return refused
	}
	if code == pfmcall.CodeAmbiguous {
		return pfmcall.AmbiguousChat(message)
	}
	return fmt.Errorf("crosschat exited %d: %s", code, message)
}

// Last is the chat's last answer.
func (verbs Verbs) Last(ctx context.Context, request chat.LastRequest) (chat.LastResult, error) {
	answer, handled, err := verbs.ask(ctx, "last", map[string]any{keyArgs: []string{request.Target}, flagJSON: true})
	if !handled {
		return verbs.ChatVerbs.Last(ctx, request)
	}
	if err != nil {
		return chat.LastResult{Chat: headless.Chat{Name: request.Target}}, err
	}
	address, text, err := ReadLastAnswer(answer.JSON)
	if address == "" {
		address = request.Target
	}
	return chat.LastResult{Chat: headless.Chat{Name: address}, Text: text}, err
}

// Capture is the chat's screen, its last tail rows.
func (verbs Verbs) Capture(ctx context.Context, target string, tail int) (chat.Captured, error) {
	args := map[string]any{keyArgs: []string{target}, "tail": strconv.Itoa(tail)}
	answer, handled, err := verbs.ask(ctx, "capture", args)
	if !handled {
		return verbs.ChatVerbs.Capture(ctx, target, tail)
	}
	return chat.Captured{Chat: headless.Chat{Name: target}, Text: answer.Text}, err
}

// Keys presses keys in the chat; with Capture the screen after them.
func (verbs Verbs) Keys(ctx context.Context, target string, request chat.KeysRequest) (chat.Keyed, error) {
	args := map[string]any{
		keyArgs: append([]string{target}, request.Keys...),
		"delay": strconv.FormatInt(request.Delay.Milliseconds(), 10),
	}
	if request.Literal {
		args["literal"] = true
	}
	if request.Capture {
		args["capture"] = true
	}
	answer, handled, err := verbs.ask(ctx, "keys", args)
	if !handled {
		return verbs.ChatVerbs.Keys(ctx, target, request)
	}
	keyed := chat.Keyed{Chat: headless.Chat{Name: target}}
	if err != nil {
		return keyed, err
	}
	keyed.Sent, keyed.Landed = chat.KeysSent{Count: len(request.Keys)}, true
	if request.Capture {
		keyed.Sent.Screen = answer.Text
	}
	return keyed, nil
}

// Call delivers one message through crosschat for caller, its session id, as `pfm chat call` does
// (force_now and then included); handled false is pfm's own call engine to run.
func (verbs Verbs) Call(ctx context.Context, request chat.CallRequest, caller string) (chat.CallResult, bool, error) {
	// crosschat's call lacks them
	if request.RequireIdle || request.Chain || request.FileBacked || request.Origin != "" {
		return chat.CallResult{}, false, nil
	}
	parsed := Parsed{
		Verb:       verbCall,
		Flags:      map[string][]string{},
		Positional: []string{request.Target, request.Message},
	}
	if request.ForceNow {
		parsed.Flags["force-now"] = []string{"true"}
	}
	if len(request.Then) > 0 {
		parsed.Flags["then"] = request.Then
	}
	routed, ok := RequestFor(parsed, Inputs{Caller: caller})
	if !ok {
		return chat.CallResult{}, false, nil
	}
	routed.Args[flagJSON] = true
	answer, handled, err := verbs.ask(ctx, routed.Tool, routed.Args, pfmcall.CodeUndelivered)
	if !handled || err != nil {
		return chat.CallResult{}, handled, err
	}
	result, err := CallResult(answer.JSON)
	return result, true, err
}
