package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/headless"
)

// The defaults of a two-way turn. The timeout is generous because the thing
// on the other end is a model doing real work, and a wait that gives up while
// it is still typing turns a working conversation into a flaky one.
const (
	askTimeoutSeconds = 600
	askSettleSeconds  = 3
)

// runHeadlessAsk is the two-way verb: say something to a running chat and come
// back with what it said.
func runHeadlessAsk(
	ctx context.Context, args []string, stdout, stderr io.Writer, runtimes ...commandRuntime,
) int {
	flags := cli.NewFlagSet(
		"chat ask",
		"usage: pfm chat ask [--timeout SECS] [--settle SECS] [--now] "+
			"[--json] [--progress] <target> <message>",
		stderr,
	)
	timeout := flags.Int("timeout", askTimeoutSeconds, "seconds to wait for the answer (0 waits forever)")
	settle := flags.Int("settle", askSettleSeconds, "seconds of quiet before an answer is finished")
	force := flags.Bool("now", false, "interrupt a working chat instead of waiting for it")
	asJSON := flags.Bool(jsonFormat, false, "emit one JSON object")
	progress := flags.Bool("progress", false, "print the chat's turns to stderr while waiting")
	// Only the flags BEFORE the name are parsed, exactly as `call` does it:
	// a message may legitimately start with a dash, and an order silently
	// eaten as a flag is an order never delivered.
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if *timeout < 0 || *settle < 0 {
		fmt.Fprintln(stderr, "pfm chat ask: --timeout and --settle must be non-negative seconds")
		return 2
	}
	if flags.NArg() < 2 {
		fmt.Fprintln(stderr, "pfm chat ask: supply a target and a message")
		flags.Usage()
		return 2
	}
	message := strings.Join(chatrouter.MessageWords(flags, args), " ")
	if strings.TrimSpace(message) == "" {
		fmt.Fprintln(stderr, "pfm chat ask: message must not be empty")
		return 2
	}
	name := flags.Arg(0)
	request := chatrouter.AskRequest{
		Target: name, Message: message,
		Timeout: *timeout, Settle: *settle, Now: *force,
	}
	if *progress {
		request.Progress = stderr
	}
	turn, err := chatVerbs(firstRuntime(runtimes)).Ask(ctx, request, messageSender(ctx, runtimes))
	var refusal pfmchat.Refusal
	switch {
	case errors.As(err, &refusal) && refusal.Code == pfmcall.CodeUnknown:
		return renderNoSuchChat(name, stdout, stderr, *asJSON)
	case errors.As(err, &refusal):
		return reportChatRefusal(askAction, err, name, stdout, stderr)
	case err != nil && turn.Name == "":
		fmt.Fprintf(stderr, "pfm chat ask: %v\n", err)
		return 1
	}
	return reportTurn(turn, err, askAction, name, time.Duration(*timeout)*time.Second, *asJSON, stdout, stderr)
}

// reportTurn renders one finished wait and answers with its exit code. It is
// the whole exit-code contract of the two-way verbs in one place.
func reportTurn(
	turn headless.Turn,
	err error,
	verb, name string,
	timeout time.Duration,
	asJSON bool,
	stdout, stderr io.Writer,
) int {
	if turn.Name == "" {
		turn.Name = name
	}
	if asJSON {
		if encodeErr := writeJSON(stdout, turn); encodeErr != nil {
			fmt.Fprintf(stderr, "pfm chat %s: encode JSON: %v\n", verb, encodeErr)
			return 1
		}
	} else if turn.Answer != "" {
		fmt.Fprintln(stdout, turn.Answer)
	}
	if turn.Superseded {
		fmt.Fprintf(
			stderr,
			"pfm chat %s: another message reached %s while this one was "+
				"waiting — the answer above is the newest one, and may be theirs\n",
			verb,
			name,
		)
	}
	switch {
	case turn.Error != "":
		fmt.Fprintf(stderr, "pfm chat %s: %s's turn ended on an API error: %s\n", verb, name, turn.Error)
		return codeTurnError
	case err == nil && turn.Superseded:
		return codeAwaitSuperseded
	case err == nil:
		return 0
	case errors.Is(err, headless.ErrAwaitTimeout):
		fmt.Fprintf(stderr, "pfm chat %s: %s\n", verb, headless.TimeoutLine(name, timeout))
		return codeAwaitTimeout
	default:
		fmt.Fprintf(stderr, "pfm chat %s: %v\n", verb, err)
		return 1
	}
}
