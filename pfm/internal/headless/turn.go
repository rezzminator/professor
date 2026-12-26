package headless

import (
	"errors"
	"fmt"
	"time"
)

// ErrAwaitTimeout ends a wait that ran out of patience. It is not a failure of
// the chat, which may still be working, so the partial Turn is returned with
// it; Turn.Delivered says whether the message was seen to arrive.
var ErrAwaitTimeout = errors.New("the chat did not answer in time")

// Turn is one exchange: what the chat did after a message was delivered to it.
// Field names are a contract — a consumer scripts against them.
type Turn struct {
	Name string `json:"name"`
	// Delivered is the PROOF the message reached the model: the engine's own
	// transcript carries a new human turn. A launch prompt that was typed but
	// never submitted leaves this false — the failure this whole type exists
	// to make impossible to miss.
	Delivered bool   `json:"delivered"`
	Answer    string `json:"answer,omitempty"`
	Engine    string `json:"engine,omitempty"`
	State     string `json:"state"`
	Tools     int    `json:"tools,omitempty"`
	// Superseded says a SECOND human turn landed while this one was waiting —
	// somebody else spoke to the chat. The answer below is the newest one, but
	// it may be answering their question, not yours.
	Superseded bool `json:"superseded,omitempty"`
	// Error is the kind of the API error the newest answer IS — Claude's
	// synthetic API-error message, Codex's errored task_complete — so a
	// refused turn never reads as a reply. Empty for a real answer.
	Error         string   `json:"error,omitempty"`
	Trace         []string `json:"trace,omitempty"`
	WaitedSeconds float64  `json:"waited_seconds"`
	// Offset is the transcript frontier this turn ended on, so a caller
	// holding a conversation open can wait for the NEXT answer from here.
	Offset int64 `json:"-"`
}

// TimeoutLine words a wait that ran out.
func TimeoutLine(name string, waited time.Duration) string {
	return fmt.Sprintf(
		"%s is still working after %ds — the message was delivered, the answer is not in yet",
		name, int(waited.Seconds()),
	)
}
