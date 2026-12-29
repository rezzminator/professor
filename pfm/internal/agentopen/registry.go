package agentopen

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type Agent struct {
	SessionID string `json:"sessionId"`
	ShortID   string `json:"id"`
	Name      string `json:"name"`
	PID       int    `json:"pid"`
	Status    string `json:"status"`
	State     string `json:"state"`
	// Kind is "background" for an agent of Claude's daemon, "interactive" for a chat in a terminal.
	Kind string `json:"kind"`
	// PIDText is the registry's pid word when it is not an integer: PID is then
	// 0, which is unknown, never "no process".
	PIDText string `json:"-"`
}

// Claude has emitted pid as both a JSON number and a quoted number across
// agent-registry versions; accept either without turning a valid registry
// into an apparent absence.
func (agent *Agent) UnmarshalJSON(content []byte) error {
	var wire struct {
		SessionID string          `json:"sessionId"`
		ShortID   string          `json:"id"`
		Name      string          `json:"name"`
		PID       json.RawMessage `json:"pid"`
		Status    string          `json:"status"`
		State     string          `json:"state"`
		Kind      string          `json:"kind"`
	}
	if err := json.Unmarshal(content, &wire); err != nil {
		return err
	}
	pid, pidText := 0, ""
	if len(wire.PID) != 0 && string(wire.PID) != "null" {
		value := strings.Trim(string(wire.PID), "\"")
		parsed, err := strconv.Atoi(value)
		if err != nil {
			pidText = value // the row stays; one odd pid never empties the registry
		}
		pid = parsed
	}
	*agent = Agent{
		SessionID: wire.SessionID,
		ShortID:   wire.ShortID,
		Name:      wire.Name,
		PID:       pid,
		Status:    wire.Status,
		State:     wire.State,
		Kind:      wire.Kind,
		PIDText:   pidText,
	}
	return nil
}

func (agent Agent) activity() string {
	if agent.Status != "" {
		return agent.Status
	}
	if agent.State != "" {
		return agent.State
	}
	return unknownState
}

// ParseAgents validates the complete JSON response. A malformed response is
// an unanswered registry, never an empty registry.
func ParseAgents(content []byte) ([]Agent, error) {
	var agents []Agent
	if err := json.Unmarshal(content, &agents); err != nil {
		return nil, fmt.Errorf("parse claude agents response: %w", err)
	}
	return agents, nil
}

func findAgent(agents []Agent, id string) (Agent, bool) {
	for _, agent := range agents {
		if agent.SessionID == id || (agent.ShortID != "" && strings.HasPrefix(id, agent.ShortID)) {
			return agent, true
		}
	}
	return Agent{}, false
}
