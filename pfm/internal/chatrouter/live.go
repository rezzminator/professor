package chatrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// LiveReading is what crosschat alone knows of the fleet's rows, by session id: the chats with a turn running,
// the ones waiting on their owner, every other running one, and the ones a schedule fired on unseen.
type LiveReading struct {
	States map[string]string
	Fired  map[string]bool
}

// Busy reports a turn running in the chat, known false for a chat crosschat does not hold running.
func (reading LiveReading) Busy(session string) (busy, known bool) {
	state, known := reading.States[session]
	return state == stateBusy, known
}

// Waiting reports the chat waiting on its owner.
func (reading LiveReading) Waiting(session string) bool {
	return reading.States[session] == stateWaiting
}

const stateWaiting = "waiting"

// Live reads every running chat's state and every fired schedule nobody has looked at. A listing that cannot
// be had is an error beside whatever the other one gave.
func (verbs Verbs) Live(ctx context.Context) (LiveReading, error) {
	reading := LiveReading{States: map[string]string{}, Fired: map[string]bool{}}
	server, err := verbs.connect(ctx)
	if err != nil {
		return reading, err
	}
	defer server.close()
	running, statesErr := states(ctx, server)
	if statesErr == nil {
		reading.States = running
	}
	if server.stopped {
		return reading, statesErr
	}
	schedules, _, schedulesErr := verbs.schedulesOn(ctx, server)
	for index := range schedules {
		if row := &schedules[index]; row.Unseen == "yes" {
			reading.Fired[row.Session] = true
		}
	}
	return reading, errors.Join(statesErr, schedulesErr)
}

// states is each running chat's state by session id.
func states(ctx context.Context, server *conn) (map[string]string, error) {
	answer, err := server.ask(ctx, newRequest("ls", map[string]any{flagJSON: true}))
	if err != nil {
		return nil, err
	}
	if answer.Exit != 0 {
		return nil, errors.New(failureLine(answer.Text))
	}
	var listing struct {
		Chats []struct {
			SessionID string `json:"session_id"`
			State     string `json:"state"`
		} `json:"chats"`
	}
	if err := json.Unmarshal(answer.JSON, &listing); err != nil {
		return nil, fmt.Errorf("read crosschat ls --json: %w", err)
	}
	states := map[string]string{}
	for _, chat := range listing.Chats {
		if chat.SessionID != "" && chat.State != stateEnded {
			states[chat.SessionID] = chat.State
		}
	}
	return states, nil
}
