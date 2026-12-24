package call

import (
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
// returning that proved target so a receipt names where the text went.
func herdrSendText(ctx context.Context, target Target, text, method string) (Target, error) {
	target, err := ProveHerdrTarget(ctx, target)
	if err != nil {
		return target, &herdr.InputNotSentError{Cause: err}
	}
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
