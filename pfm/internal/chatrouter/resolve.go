package chatrouter

// Naming a chat to crosschat: what `crosschat resolve` answers, and the address a command that streams is given.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/chat"
)

// resolved is `crosschat resolve`'s answer.
type resolved struct {
	ChatID    string `json:"chat_id"`
	Engine    string `json:"engine"`
	SessionID string `json:"session_id"`
	State     string `json:"state"`
	Terminal  string `json:"terminal"`
	Name      string `json:"name"`
	// Seat is the chat's seat as its pane was shown before a kill (stop); no other verb sets it.
	Seat chat.CallTarget `json:"-"`
}

func (verbs Verbs) resolved(ctx context.Context, server *conn, target string) (resolved, error) {
	answer, err := verbs.request(ctx, server, "resolve", target, nil, nil)
	if err != nil {
		return resolved{}, err
	}
	var row resolved
	if err := json.Unmarshal(answer.JSON, &row); err != nil {
		return resolved{}, fmt.Errorf("read crosschat resolve: %w", err)
	}
	return row, nil
}

// located is the address crosschat answers to for target, asked before a command that streams: target
// itself, or the session id found for a name crosschat does not know.
func (verbs Verbs) located(ctx context.Context, server *conn, target string) (string, error) {
	answer, err := server.ask(ctx, newRequest("resolve", nil, target))
	if err != nil {
		return "", err
	}
	if answer.Exit == 0 {
		return target, nil
	}
	row, err := verbs.resolved(ctx, server, target)
	if err != nil {
		return "", err
	}
	if row.SessionID != "" {
		return row.SessionID, nil
	}
	return row.ChatID, nil
}

// lookupFailure codes a chat that could not be looked up; a refusal keeps its own code.
func lookupFailure(err error) error {
	var refusal chat.Refusal
	if errors.As(err, &refusal) {
		return err
	}
	return chat.LookupFailed(err)
}
