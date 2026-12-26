package call

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/herdr"
)

// herdrSendText proves the seat, then sends text to the pane it holds now,
// returning that proved target so a receipt names where the text went. A proof
// that names no chat keeps the caller's: a later steer is for that chat alone.
func herdrSendText(ctx context.Context, target Target, text, method string) (Target, error) {
	chat := target.ID
	target, err := ProveHerdrTarget(ctx, target)
	if err != nil {
		return target, &herdr.InputNotSentError{Cause: err}
	}
	target.ID = cmp.Or(target.ID, chat)
	result, err := herdr.SeatRequest(
		ctx,
		target.SocketPath,
		method,
		map[string]any{"pane_id": target.Pane, "text": text},
	)
	if err != nil {
		return target, fmt.Errorf("send literal to Herdr pane %s: %w", target.Pane, err)
	}
	var ack struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(result, &ack); err != nil {
		return target, fmt.Errorf("decode Herdr literal acknowledgement for %s: %w", target.Pane, err)
	}
	if ack.Type != "ok" {
		return target, fmt.Errorf("herdr literal acknowledgement for %s: unexpected type %q", target.Pane, ack.Type)
	}
	return target, nil
}

// herdrReadPane is one pane.read of target's pane; it proves no owner, which a
// caller about to type into the pane has done itself.
func herdrReadPane(ctx context.Context, target Target, lines int, source, format string) (string, string, error) {
	limit := lines
	if limit <= 0 || limit > herdrRecentLines {
		limit = herdrRecentLines
	}
	var stripANSI *bool
	if format == "ansi" {
		strip := false
		stripANSI = &strip
	}
	result, err := herdr.SeatRequest(ctx, target.SocketPath, "pane.read", struct {
		Pane      string `json:"pane_id"`
		Source    string `json:"source"`
		Lines     int    `json:"lines"`
		Format    string `json:"format,omitempty"`
		StripANSI *bool  `json:"strip_ansi,omitempty"`
	}{target.Pane, source, limit, format, stripANSI})
	if err != nil {
		return "", "", fmt.Errorf("herdr capture %q on %q: %w", target.Pane, target.SocketPath, err)
	}
	var response struct {
		Type string `json:"type"`
		Read *struct {
			Format    string          `json:"format"`
			Pane      string          `json:"pane_id"`
			Workspace string          `json:"workspace_id"`
			Text      *string         `json:"text"`
			Truncated json.RawMessage `json:"truncated"`
		} `json:"read"`
	}
	if err := json.Unmarshal(result, &response); err != nil {
		return "", "", fmt.Errorf("decode herdr capture %q: %w", target.Pane, err)
	}
	if response.Type != "pane_read" || response.Read == nil || response.Read.Text == nil {
		return "", "", fmt.Errorf("herdr capture %q: malformed pane_read result (type %q)", target.Pane, response.Type)
	}
	if format != "" && response.Read.Format != format {
		return "", "", fmt.Errorf(
			"herdr capture %q: requested format %q, received %q", target.Pane, format, response.Read.Format,
		)
	}
	if response.Read.Pane != target.Pane && response.Read.Workspace+":"+response.Read.Pane != target.Pane {
		return "", "", fmt.Errorf("herdr capture %q: result belongs to pane %q", target.Pane, response.Read.Pane)
	}
	// truncated only labels the detail: a reply without it, or with a value
	// that is not a bool, is still the screen.
	truncated := string(response.Read.Truncated) == "true"
	detail := ""
	if lines <= 0 || lines > herdrRecentLines || truncated {
		detail = fmt.Sprintf("Herdr recent snapshot limited to %d lines; truncated=%t", limit, truncated)
	}
	return *response.Read.Text, detail, nil
}
