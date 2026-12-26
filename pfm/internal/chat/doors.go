package chat

import (
	"errors"
	"fmt"
	"strings"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
)

// A chat function has two doors, `pfm chat {verb}` and the chat MCP tool of the same name. Every outcome
// either door answers is decided here, once; a door only wraps it in its envelope (the CLI's stderr line and
// exit code, the MCP's receipt). A refusal is a pfmcall.Refusal, whose wording lives in package call.

// The status words of a refusal only these verbs answer.
const (
	statusInProgress  = "in_progress"
	statusUnsupported = "unsupported"
)

// TargetRefusal is a verb's target failure as both doors answer it: a name nothing answers to is
// pfmcall.UnknownChat, a name several chats answer to an ambiguous refusal listing them; a scan that could not
// look stays the error it is.
func TargetRefusal(err error, name string) error {
	var ambiguous *headless.AmbiguousTargetError
	switch {
	case errors.Is(err, ErrUnknownChat):
		return pfmcall.UnknownChat(name)
	case errors.As(err, &ambiguous):
		return pfmcall.AmbiguousChat(ambiguous.Error())
	}
	return err
}

// TargetFailure is a verb's target failure as one refusal, its code from pfm chat's table: TargetRefusal's
// refusal, or a scan that could not look as LookupFailed.
func TargetFailure(err error, name string) Refusal {
	var refusal Refusal
	if errors.As(TargetRefusal(err, name), &refusal) {
		return refusal
	}
	return LookupFailed(err)
}

// Captured is what chat capture read: the chat, its seat, the screen text and whether a tail cut it.
type Captured struct {
	Chat      headless.Chat
	Seat      CallTarget
	Text      string
	Truncated bool
}

// TailRows drops a capture's trailing blank rows — a screen's unpainted bottom, never its content — and keeps its
// last n rows, ending in a newline; n 0 or less keeps every row. cut says rows were dropped from the top.
func TailRows(text string, n int) (kept string, cut bool) {
	rows := strings.Split(strings.TrimRight(text, "\n"), "\n")
	for len(rows) > 0 && strings.TrimSpace(rows[len(rows)-1]) == "" {
		rows = rows[:len(rows)-1]
	}
	if n > 0 && len(rows) > n {
		rows, cut = rows[len(rows)-n:], true
	}
	if len(rows) == 0 {
		return "", cut
	}
	return strings.Join(rows, "\n") + "\n", cut
}

// Keyed is what chat keys sent: the chat, its seat, the keys that landed, and whether every key landed (Landed
// stays true when only the read-back after them failed).
type Keyed struct {
	Chat   headless.Chat
	Seat   CallTarget
	Sent   KeysSent
	Landed bool
}

// LastRefusal is a last answer's failure as both doors answer it, given what LastAnswer returned; a failure
// that is no refusal (a step that could not run) stays the error it is.
func LastRefusal(err error, result LastResult, name string) error {
	var target *TargetError
	switch {
	case errors.As(err, &target):
		return TargetRefusal(err, name)
	case errors.Is(err, ErrNoTranscript) && result.Chat.Engine == pfmengine.OpenCode:
		return pfmcall.Refusal{Status: statusUnsupported, Code: 1, Message: fmt.Sprintf(
			"reading OpenCode session content is not supported (%q)", result.Chat.Name)}
	case errors.Is(err, ErrNoTranscript):
		return pfmcall.NoTranscript(result.Chat.Name)
	case errors.Is(err, ErrNoAnswer):
		return pfmcall.NotAnswered(result.Chat.Name)
	case errors.Is(err, ErrTurnInProgress):
		return pfmcall.Refusal{Status: statusInProgress, Code: 1, Message: err.Error()}
	}
	return err
}

// StatusCode is a status's code at both doors: 0 for a chat that is alive, pfmcall.CodeDead for one that is not.
func StatusCode(status headless.Status) int {
	if status.Alive() {
		return 0
	}
	return pfmcall.CodeDead
}

// The call engine's vocabulary, re-exported so a door above the chat verbs
// (the MCP server) reaches a pane through this package alone.
type (
	// CallEngine is the guarded call transport.
	CallEngine = pfmcall.Engine
	// CallTarget is one resolved seat: backend, socket and pane.
	CallTarget = pfmcall.Target
	// CallRequest is one call delivery.
	CallRequest = pfmcall.Request
	// CallResult is a call delivery's outcome.
	CallResult = pfmcall.Result
	// Refusal is a chat function's refusal as both its doors answer it.
	Refusal = pfmcall.Refusal
)

// CallSender is who a call is from, as far as its door knows.
type CallSender struct {
	// Session is the sending chat's session id.
	Session string
	// ReplyVia is a sender on another machine, {link}:{chat}.
	ReplyVia string
	// Ambient allows the sender to be this process's own chat: its stated CHAT_SENDER_SESSION, else the
	// chat it runs inside. A shared daemon, whose process is no sender, leaves it false.
	Ambient bool
	// AllowUnsigned sends even when no sender is found.
	AllowUnsigned bool
}

// The call engine's result codes a door maps onto its own statuses.
const (
	CodeAmbiguous   = pfmcall.CodeAmbiguous
	CodeUnknown     = pfmcall.CodeUnknown
	CodeDead        = pfmcall.CodeDead
	CodeUndelivered = pfmcall.CodeUndelivered
)

// The status words of an ambiguous name and of a step that could not run (pfmcall).
const (
	StatusAmbiguous = pfmcall.StatusAmbiguous
	StatusError     = pfmcall.StatusError
)

// LookupFailed is a target lookup that could not look, as both doors answer it (pfmcall.LookupFailed).
var LookupFailed = pfmcall.LookupFailed

// UnknownChat refuses a name no chat answers to (pfmcall.UnknownChat).
var UnknownChat = pfmcall.UnknownChat

// ExitRefusal is the refusal an exit code of `pfm chat {verb}` stands for (pfmcall.ExitRefusal).
var ExitRefusal = pfmcall.ExitRefusal

// ErrUnsigned is call's refusal to send a message it could not sign.
var ErrUnsigned = pfmcall.ErrUnsigned

// LastRequest names the chat whose newest answer to read.
type LastRequest struct {
	Target string
}

// LastResult is the newest assistant turn — the last thing the chat SAID,
// however many tool calls have happened since.
type LastResult struct {
	Chat headless.Chat
	Text string
}
