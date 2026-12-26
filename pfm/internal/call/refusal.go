package call

import (
	"errors"
	"fmt"
	"strings"
)

// Refusal is a chat function's refusal as both of its doors answer it: `pfm chat {verb}` prints Message on its
// verb's stderr line and exits Code; the chat MCP tool returns a receipt of Status, Code and Message. Each
// refusal is worded here once, so the two doors can never word one refusal two ways.
type Refusal struct {
	Status  string
	Code    int
	Message string
}

func (refusal Refusal) Error() string { return refusal.Message }

// The status words a refusal's receipt carries.
const (
	StatusNotFound    = "not_found"
	StatusDead        = "dead"
	StatusNotAnswered = "not_answered"
	StatusAmbiguous   = "ambiguous"
	StatusError       = "error"
)

// CodeLookupFailed is the code of a target lookup that could not look (a fleet that could not be read): the exit
// `pfm chat` has always given it, the number CodeAmbiguous and a usage error share.
const CodeLookupFailed = 2

// UnknownChat refuses a name no chat answers to.
func UnknownChat(name string) Refusal {
	return Refusal{Status: StatusNotFound, Code: CodeUnknown, Message: fmt.Sprintf("no chat named %q", name)}
}

// AmbiguousChat refuses a name several chats answer to; candidates lists them.
func AmbiguousChat(candidates string) Refusal {
	return Refusal{Status: StatusAmbiguous, Code: CodeAmbiguous, Message: candidates}
}

// LookupFailed is a target lookup that could not look, as both doors answer it: never a refusal of the name, so
// the MCP answers it as a tool error carrying this receipt, the CLI exits its code.
func LookupFailed(err error) Refusal {
	return Refusal{Status: StatusError, Code: CodeLookupFailed, Message: err.Error()}
}

// NotRunning refuses to drive or read the pane of a chat that has none running.
func NotRunning(name string) Refusal {
	return Refusal{Status: StatusDead, Code: CodeDead, Message: fmt.Sprintf("%q is not running", name)}
}

// NotAnswered refuses a last answer of a chat whose transcript holds none yet.
func NotAnswered(name string) Refusal {
	return Refusal{Status: StatusNotAnswered, Code: CodeDead, Message: fmt.Sprintf("%q has not answered yet", name)}
}

// NoTranscript refuses a last answer of a chat that has not written a transcript yet.
func NoTranscript(name string) Refusal {
	return Refusal{
		Status: StatusNotAnswered, Code: CodeDead, Message: fmt.Sprintf("%q has not written a transcript yet", name),
	}
}

// ExitRefusal is the refusal an exit code of `pfm chat {verb}` stands for, with the verb's own message: CodeUnknown
// and CodeDead are refusals, any other code is not (ok false).
func ExitRefusal(code int, message string) (Refusal, bool) {
	switch code {
	case CodeUnknown:
		return Refusal{Status: StatusNotFound, Code: code, Message: message}, true
	case CodeDead:
		return Refusal{Status: StatusDead, Code: code, Message: message}, true
	}
	return Refusal{}, false
}

// RefuseMessage refuses, before any chat is asked for, what a call never sends: a /compact, an empty
// message, or a then steer that is empty or a /compact; false is a message fit to send.
func RefuseMessage(message string, then []string) (Result, bool) {
	if refusal, compacts := refuseCompact(message); compacts {
		return refusal, true
	}
	if message == "" {
		return refuseEmpty(), true
	}
	return refuseSteers(then)
}

func refuseEmpty() Result { return refused(CodeUndelivered, "refusing to call an empty message") }

func refuseSteers(then []string) (Result, bool) {
	for _, steer := range then {
		if strings.TrimSpace(steer) == "" {
			return refused(CodeUndelivered, "ERROR: a then steer must be non-empty"), true
		}
		if isCompactCommand(steer) {
			return refused(
				CodeUndelivered,
				"ERROR: a then steer must not itself start with /compact — compact-steering-into-compact recurses and loses the thread. pfm never types a compaction: Claude compacts through the handoff-compaction plugin, Codex and OpenCode through their own auto-compaction. Nothing was typed.",
			), true
		}
	}
	return Result{}, false
}

// refuseCompact refuses a message that is a /compact command; false is any other message.
func refuseCompact(message string) (Result, bool) {
	if !isCompactCommand(message) {
		return Result{}, false
	}
	return refused(
		CodeUndelivered,
		"ABORT: /compact is never called — pfm never types a compaction: "+
			"Claude compacts through the handoff-compaction plugin, Codex and OpenCode "+
			"through their own auto-compaction. Nothing was typed.",
	), true
}

// RefuseUnsigned refuses a message no sender could be named for (ErrUnsigned).
func RefuseUnsigned() Result { return refused(CodeUndelivered, unsignedError().Error()) }

// ErrUnsigned is call's refusal of a message no sender could be derived for. The recipient of an
// unsigned message is asked to act on an instruction from nobody, and only the sender, told here,
// can still repair the identity.
var ErrUnsigned = errors.New("refusing to send an UNSIGNED message")

// unsignedError is the refusal's text: why no sender could be derived, and what to do about it.
func unsignedError() error {
	return fmt.Errorf(
		"%w: this process derived no identity of its own, so the recipient "+
			"would be asked to act on an instruction from nobody. If this ran "+
			"DETACHED (setsid/nohup/disowned), that is why: detaching severs "+
			"the process chain the handle is recovered from. Send from the "+
			"chat itself, state the identity (%s=$(pfm whoami) %s=<label> "+
			"<command>), or pass --allow-unsigned to send it anyway",
		ErrUnsigned, SenderSessionEnv, SenderLabelEnv,
	)
}
