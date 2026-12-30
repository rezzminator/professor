package gather

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/herdr"
)

// The kinds of session reference Herdr keeps of a pane.
const (
	HerdrClaimID   = "id"
	HerdrClaimPath = "path"
)

// HerdrClaim is a pane's agent_session: the session an integration (Source) told Herdr the pane runs, by its id
// or by its file.
type HerdrClaim struct {
	Source string `json:"source"`
	Kind   string `json:"kind"`
	Value  string `json:"value"`
}

// DecodeHerdrClaim reads a pane's agent_session. named is false for a pane that names none; one that cannot be
// read is an error, never "none".
func DecodeHerdrClaim(raw json.RawMessage) (claim HerdrClaim, named bool, err error) {
	if value := strings.TrimSpace(string(raw)); value == "" || value == "null" {
		return claim, false, nil
	}
	if err := json.Unmarshal(raw, &claim); err != nil {
		return claim, false, fmt.Errorf("decode: %w", err)
	}
	if claim.Value == "" {
		return claim, false, fmt.Errorf("incomplete: %s", raw)
	}
	return claim, true, nil
}

// FromOMP reports a claim of Herdr's own omp integration.
func (claim HerdrClaim) FromOMP() bool { return claim.Source == herdr.OMPSource() }

// OMPChat is the chat an omp claim names: the id in its session file's name, for a file kept as a chat of one of
// roots, omp's agent directories. Any other file, a sub-agent's or one pfm does not index, is an error.
func (claim HerdrClaim) OMPChat(roots []string) (string, error) {
	switch claim.Kind {
	case HerdrClaimID:
		return claim.Value, nil
	case HerdrClaimPath:
		if id := OMPChatOfFile(roots, claim.Value); id != "" {
			return id, nil
		}
		return "", fmt.Errorf("session file %q is no omp chat under %q", claim.Value, roots)
	}
	return "", fmt.Errorf("unsupported kind %q", claim.Kind)
}

// OMPChatOfFile is the chat an omp session file under one of roots holds, "" for any other file.
func OMPChatOfFile(roots []string, path string) string { return newOMPNames(roots, nil).ofFile(path) }

// HerdrOMPChat is the omp chat session, a pane's agent_session, names, "" when Herdr's omp integration names none.
func HerdrOMPChat(session json.RawMessage, roots []string) (string, error) {
	claim, named, err := DecodeHerdrClaim(session)
	if err != nil || !named || !claim.FromOMP() {
		return "", err
	}
	return claim.OMPChat(roots)
}

// herdrPaneParam names the pane a Herdr request is about.
const herdrPaneParam = "pane_id"

// ReadHerdrOMPChat is HerdrOMPChat of pane, asked of the Herdr server at socket.
func ReadHerdrOMPChat(ctx context.Context, socket, pane string, roots []string) (string, error) {
	body, err := herdr.SeatRequest(ctx, socket, "pane.get", map[string]string{herdrPaneParam: pane})
	if err != nil {
		return "", err
	}
	var info struct {
		Pane struct {
			ID      string          `json:"pane_id"`
			Session json.RawMessage `json:"agent_session"`
		} `json:"pane"`
	}
	if err := json.Unmarshal(body, &info); err != nil {
		return "", fmt.Errorf("decode pane %s: %w", pane, err)
	}
	if info.Pane.ID != pane {
		return "", fmt.Errorf("pane %s answered as another pane: %s", pane, body)
	}
	chat, err := HerdrOMPChat(info.Pane.Session, roots)
	if err != nil {
		return "", fmt.Errorf("agent_session of pane %s: %w", pane, err)
	}
	return chat, nil
}
