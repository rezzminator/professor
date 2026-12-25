package call

import (
	"context"
	"fmt"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// refuseTrustDialog turns base into the refusal for a pane held at Claude Code's
// folder-trust dialog. A key there can select "No, exit", and trusting a folder
// or repository is the human's decision, so nothing is typed or pressed — not
// even a force-now Escape.
func refuseTrustDialog(base Result, pane, capture string) (Result, bool) {
	if !pfmengine.ClaudeTrustDialog(capture) {
		return base, false
	}
	base.Code = CodeUndelivered
	base.Message = fmt.Sprintf(
		"ABORT: %q is held at Claude Code's folder-trust dialog; nothing was typed or pressed "+
			"(attach it and choose %s yourself)",
		pane,
		pfmengine.ClaudeTrustYesOption,
	)
	return base, true
}

// RescueOutcome is what RescueLaunchPrompt did to the pane.
type RescueOutcome int

const (
	// RescueNotSent: no retry was completed — the pane could not be read, or a
	// key failed to reach tmux.
	RescueNotSent RescueOutcome = iota
	// RescueKeysPressed: the dismiss and the Enter were both delivered.
	RescueKeysPressed
	// RescueTrustHeld: the pane is Claude Code's folder-trust dialog; no key
	// goes to it, because its default row is "No, exit".
	RescueTrustHeld
	// RescueStartHeld: a Codex or OpenCode start is held at a dialog only the
	// person may answer (StartHoldShown); no key is pressed on it.
	RescueStartHeld
)

// RescueLaunchPrompt presses the keys a human presses when a launch prompt is
// sitting typed-but-unsent: Escape to clear the startup overlay that swallowed
// the submit, settle, then Enter. The pane is read before each key: Claude
// Code's folder-trust dialog takes both as "No, exit", and a held Codex or
// OpenCode start (returned with RescueStartHeld) is a question for the person.
// Either is reported and left alone, and a pane that cannot be read gets no key.
func RescueLaunchPrompt(
	ctx context.Context,
	tmux Tmux,
	engine pfmengine.ID,
	socketPath, pane string,
	clk clock.Clock,
	settle time.Duration,
) (RescueOutcome, StartHold, error) {
	for press, key := range []string{"Escape", "Enter"} {
		if press > 0 {
			if err := clk.Sleep(ctx, settle); err != nil {
				return RescueNotSent, StartHold{}, err
			}
		}
		capture, err := tmux.Capture(ctx, socketPath, pane, false, 0)
		if err != nil {
			return RescueNotSent, StartHold{}, fmt.Errorf("read %s before the retry: %w", pane, err)
		}
		if pfmengine.ClaudeTrustDialog(capture) {
			return RescueTrustHeld, StartHold{}, nil
		}
		if hold, held := StartHoldShown(engine, capture); held {
			return RescueStartHeld, hold, nil
		}
		if err := tmux.SendKey(ctx, socketPath, pane, key); err != nil {
			return RescueNotSent, StartHold{}, fmt.Errorf("press %s on %s: %w", key, pane, err)
		}
	}
	return RescueKeysPressed, StartHold{}, nil
}
