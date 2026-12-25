package reload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// thenBootPoll is the first look for the reborn chat's input box. On tmux the
// looks double from it to a second apart; a native chat is looked at that often
// all along.
const thenBootPoll = 200 * time.Millisecond

func deliverThen(
	ctx context.Context,
	request Request,
	options Options,
	tmux Tmux,
	proc Process,
	stderr io.Writer,
) error {
	// Idempotent: a direct-call test never routes through Run's defaults().
	options.defaults()
	pace := clock.Pace{Clock: options.Clock, Every: time.Second}
	pace.Hurry(thenBootPoll)
	var answered time.Time
	for i := 0; i < options.ThenTries; {
		capture, err := tmux.CaptureScreen(ctx, request.target())
		switch {
		case err != nil:
			fmt.Fprintf(stderr, "pfm chat reload --then: capture input box (try %d): %v\n", i+1, err)
		case pfmengine.ClaudeTrustDialog(capture):
			return trustDialogError(request.Pane)
		default:
			if trustPromptShown(capture) {
				// One Enter answers the prompt; another needs the prompt still
				// standing a whole interval later, never the frame that preceded it.
				if answered.IsZero() || options.Clock.Now().Sub(answered) >= pace.Every {
					if err := tmux.SendKey(ctx, request.target(), "Enter"); err != nil {
						return fmt.Errorf("reload --then: accept trust prompt: %w", err)
					}
					answered = options.Clock.Now()
				}
				break
			}
			if composerDrawn(capture) {
				goto ready
			}
		}
		full, err := pace.Next(ctx)
		if err != nil {
			return err
		}
		if full {
			i++
		}
	}
	return fmt.Errorf("reload --then: input box never appeared")
ready:
	// A respawn returns before the child necessarily reaches Claude. Prove the
	// process only after the input box appears; checking immediately after
	// respawn races normal startup and drops an otherwise deliverable baton.
	panePID, err := currentPanePID(ctx, request.SocketPath, request.Pane, tmux)
	if err != nil {
		return fmt.Errorf("reload --then: refresh reborn pane process: %w", err)
	}
	live, err := engineLive(proc, panePID, request.Engine, request.claudeBinary(), request.CodexBinary)
	if err != nil {
		return fmt.Errorf("reload --then: prove live Claude: %w", err)
	}
	if !live {
		return fmt.Errorf("reload --then: no live %s on the pane", engineLabel(request.Engine))
	}
	// Prove the reborn composer empty immediately before either engine's
	// send. A resumed draft must never become part of the wake prompt.
	baseline, err := tmux.CaptureScreen(ctx, request.target())
	if err != nil {
		return fmt.Errorf("reload --then: read composer before delivery: %w", err)
	}
	if !composerDrawn(baseline) || selectorOpen(baseline) || pfmengine.ClaudeTrustDialog(baseline) ||
		pfmcall.IsFooterBusy(request.Engine, baseline) {
		return errors.New("reload --then: composer changed before delivery; nothing was typed")
	}
	empty, draft, err := reloadComposerEmpty(baseline, tmuxPane(request, tmux).styled(ctx))
	if err != nil {
		return fmt.Errorf("reload --then: %w", err)
	}
	if !empty {
		return fmt.Errorf("reload --then: %w", composerDraftError(draft))
	}
	return sendThen(ctx, request, options, tmux, baseline, stderr)
}

// trustPromptShown reports Claude's prompt to trust the directory or its settings.
func trustPromptShown(capture string) bool {
	return strings.Contains(capture, "Trust this directory?") || strings.Contains(capture, "trust these settings")
}
