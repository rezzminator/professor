package call

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/herdr"
)

// A busy footer does not make the composer unsafe: it is the engine's queue.
// Native Claude still requires the full bounded box, including wrapped lines.
func herdrComposerEmpty(ctx context.Context, target Target, id pfmengine.ID, screen string) (bool, error) {
	// An engine this binary cannot name may be native Claude: it must show the
	// full bounded box empty too.
	descriptor, lookupErr := pfmengine.Lookup(id)
	nativePrompt := lookupErr != nil || descriptor.HerdrNativePrompt
	ready := func(capture string) bool {
		return ComposerRowShown(capture) && SelectorLine(capture) == "" &&
			!pfmengine.ClaudeTrustDialog(capture) &&
			(!nativePrompt || ComposerBoxEmpty(capture))
	}
	if !ready(screen) {
		return false, nil
	}
	empty, _, err := ComposerEmpty(screen, func() (string, error) {
		styled, readErr := herdrRawCapture(ctx, target, "ansi")
		if readErr != nil {
			return "", readErr
		}
		if !ready(styled) {
			return "", fmt.Errorf("herdr composer changed while checking styling")
		}
		return styled, nil
	})
	return empty, err
}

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

func herdrInputUnsent(err error) bool {
	var unsent *herdr.InputNotSentError
	if errors.As(err, &unsent) {
		return true
	}
	var tooLarge *herdr.RequestTooLargeError
	if errors.As(err, &tooLarge) {
		return true
	}
	var refusal *herdr.Refusal
	if errors.As(err, &refusal) {
		switch refusal.Code {
		case "agent_not_ready", "agent_blocked", "empty_agent_prompt", "agent_not_found", "pane_not_found":
			return true
		}
	}
	return false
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
