package chatrouter

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/headless"
)

// AskRequest is one message whose answer is waited for. Timeout and Settle are seconds, Timeout 0 for no
// limit; Progress, unless nil, gets the chat's turns as they happen.
type AskRequest struct {
	Target, Message string
	Timeout, Settle int
	Now             bool
	Progress        io.Writer
}

// Ask sends a message and returns the turn that answered it: headless.ErrAwaitTimeout with the turn
// when it did not answer in time, a refusal when the message was not sent or not delivered.
func (verbs Verbs) Ask(ctx context.Context, request AskRequest, sender chat.CallSender) (headless.Turn, error) {
	var turn headless.Turn
	server, err := verbs.connect(ctx)
	if err != nil {
		return turn, err
	}
	defer server.close()
	row, err := verbs.resolved(ctx, server, request.Target)
	if err != nil {
		return turn, err
	}
	signer, err := verbs.signature(ctx, server, sender)
	if err != nil {
		return turn, err
	}
	if !signer.signed {
		refusal := pfmcall.RefuseUnsigned()
		return turn, pfmcall.Refusal{Status: refusal.Status, Code: refusal.Code, Message: refusal.Message}
	}
	flags := map[string]any{
		flagJSON:  true,
		"timeout": strconv.Itoa(request.Timeout),
		"settle":  strconv.Itoa(request.Settle),
	}
	if request.Now {
		flags["now"] = true
	}
	if sender.ReplyVia != "" {
		flags[flagReplyVia] = sender.ReplyVia
	}
	answer, err := verbs.askAnswer(ctx, server, request, row.address(), flags)
	if err != nil {
		return turn, err
	}
	turn, err = readTurn(answer.JSON)
	if turn.Delivered {
		verbs.record(ctx, chat.CallRequest{Target: request.Target, Message: request.Message}, signer)
	}
	return turn, err
}

// askAnswer is crosschat's answer to an ask: over MCP, or through its command line when the turns are
// to be printed as they happen.
func (verbs Verbs) askAnswer(
	ctx context.Context, server *conn, request AskRequest, address string, flags map[string]any,
) (Answer, error) {
	var answer Answer
	if request.Progress == nil {
		var err error
		if answer, err = server.ask(ctx, newRequest("ask", flags, address, request.Message)); err != nil {
			return answer, err
		}
	} else {
		router, err := LocateCrosschat(verbs.Env, verbs.Runner)
		if err != nil {
			return answer, err
		}
		flags["progress"] = true
		if answer, err = router.runAnswer(
			ctx,
			newRequest("ask", flags, address, request.Message),
			request.Progress,
		); err != nil {
			return answer, err
		}
	}
	if answer.Exit != 0 && (!slices.Contains(askCodes, answer.Exit) || len(answer.JSON) == 0) {
		return answer, refuseChat(answer, request.Target)
	}
	return answer, nil
}

// errorLineFilter passes crosschat's progress lines through and keeps its own error line back, which
// pfm words itself.
type errorLineFilter struct {
	out     io.Writer
	pending []byte
	failure string
}

func (filter *errorLineFilter) Write(data []byte) (int, error) {
	filter.pending = append(filter.pending, data...)
	for {
		at := bytes.IndexByte(filter.pending, '\n')
		if at < 0 {
			return len(data), nil
		}
		if err := filter.line(string(filter.pending[:at+1])); err != nil {
			return len(data), err
		}
		filter.pending = filter.pending[at+1:]
	}
}

func (filter *errorLineFilter) line(line string) error {
	if strings.HasPrefix(line, "crosschat: ") {
		filter.failure = line
		return nil
	}
	if _, err := io.WriteString(filter.out, line); err != nil {
		return fmt.Errorf("print the chat's turn: %w", err)
	}
	return nil
}

func (filter *errorLineFilter) flush() error {
	if len(filter.pending) == 0 {
		return nil
	}
	rest := string(filter.pending)
	filter.pending = nil
	return filter.line(rest)
}

// readTurn reads `crosschat ask --json` into pfm's turn and what ended the wait.
func readTurn(data []byte) (headless.Turn, error) {
	var row struct {
		To            string   `json:"to"`
		Address       string   `json:"address"` // new's result names its chat here
		Outcome       string   `json:"outcome"`
		Answer        string   `json:"answer"`
		Error         string   `json:"error"`
		Tools         int      `json:"tools"`
		Trace         []string `json:"trace"`
		Engine        string   `json:"engine"`
		State         string   `json:"state"`
		WaitedSeconds float64  `json:"waited_seconds"`
	}
	if err := json.Unmarshal(data, &row); err != nil {
		return headless.Turn{}, fmt.Errorf("read crosschat ask --json: %w", err)
	}
	turn := headless.Turn{
		Name: row.To, Answer: row.Answer, Engine: row.Engine, State: state(row.State), Tools: row.Tools,
		Trace: row.Trace, WaitedSeconds: row.WaitedSeconds, Delivered: true,
	}
	switch row.Outcome {
	case "answered":
	case "superseded":
		turn.Superseded = true
	case "timeout":
		return turn, headless.ErrAwaitTimeout
	case "ended":
		return turn, pfmcall.Refusal{
			Status: pfmcall.StatusDead, Code: pfmcall.CodeDead,
			Message: cmp.Or(row.To, row.Address) + " ended before it answered",
		}
	case "undelivered":
		turn.Delivered = false
		message := "not delivered to " + row.To
		if row.Error != "" {
			message += ": " + row.Error
		}
		return turn, pfmcall.Refusal{Status: pfmcall.StatusError, Code: pfmcall.CodeUndelivered, Message: message}
	case "turn_error":
		turn.Error = row.Error
		if row.Answer == "" {
			return turn, fmt.Errorf("%s: the turn failed: %s", row.To, row.Error)
		}
	default:
		return turn, fmt.Errorf("crosschat ask ended on %q, which pfm does not know", row.Outcome)
	}
	return turn, nil
}
