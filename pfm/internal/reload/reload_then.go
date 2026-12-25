package reload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// thenBootPoll is the first look for the reborn chat's input box; the looks
// double from it to a second apart.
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
	for i := 0; i < options.ThenTries; {
		capture, err := tmux.CaptureScreen(ctx, request.target())
		switch {
		case err != nil:
			fmt.Fprintf(stderr, "pfm chat reload --then: capture input box (try %d): %v\n", i+1, err)
		case pfmengine.ClaudeTrustDialog(capture):
			return trustDialogError(request.Pane)
		default:
			trustPrompt := false
			for _, needle := range []string{"Trust this directory?", "trust these settings"} {
				if strings.Contains(capture, needle) {
					if err := tmux.SendKey(ctx, request.target(), "Enter"); err != nil {
						return fmt.Errorf("reload --then: accept trust prompt: %w", err)
					}
					trustPrompt = true
				}
			}
			if trustPrompt {
				i++
				continue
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
	if request.Engine == pfmengine.Codex {
		return deliverCodexThen(ctx, request, options, tmux, stderr)
	}
	if err := tmux.SendLiteral(ctx, request.target(), request.Then); err != nil {
		return fmt.Errorf("reload --then: type prompt: %w", err)
	}
	flat := strings.Join(strings.Fields(request.Then), " ")
	needle := flat
	if len(needle) > 40 {
		needle = needle[len(needle)-40:]
	}
	typed := false
	for i := 0; i < 40; i++ {
		capture, err := tmux.CaptureScreen(ctx, request.target())
		if err != nil {
			fmt.Fprintf(stderr, "pfm chat reload --then: confirm typed text (try %d): %v\n", i+1, err)
			continue
		}
		// A resumed session (--resume / resume <id>, reload.go:339-340,
		// :380-381) renders its prior transcript in scrollback, and any
		// message the human pasted earlier in that conversation re-renders
		// as its own "[Pasted text #N +M lines]" placeholder there. Only the
		// ACTIVE composer line — not the whole pane — can prove THIS send;
		// scanning the full capture would let a stale placeholder from a
		// past turn stand in for text that never landed.
		composer := composerText(capture)
		hasTail := strings.Contains(squashSpace(composer), squashSpace(needle))
		hasPlaceholder := pfmcall.HasPastePlaceholder(composer)
		// capture != baseline is a weak, supporting signal only: both TUIs
		// animate every frame (spinners, token counters, clocks), so the
		// pane differs from any baseline within a beat regardless of
		// whether our text landed. The composer-scoped needle/placeholder
		// check above carries the real proof; this only guards against a
		// placeholder that was already sitting in the composer (not
		// scrollback) before we typed.
		changed := capture != baseline
		if changed && (hasTail || hasPlaceholder) {
			typed = true
			break
		}
		if err := options.Clock.Sleep(ctx, 200*time.Millisecond); err != nil {
			return err
		}
	}
	if !typed {
		return errors.New(
			"reload --then: typed text never rendered in the composer — looked for the prompt's tail text or a new paste placeholder there, but neither appeared — refusing blind Enter",
		)
	}
	// The submit proof reuses the SAME tail needle the typed proof just saw
	// present. Evidence seen present and then seen absent is a real transition;
	// the head of the prompt, which this used to look for, was never verified
	// present at all — and in a draft long enough to scroll inside the box, the
	// head has scrolled out of view before the first Enter, so its absence
	// would report a submission that never happened. The tail stays visible:
	// the cursor sits at the end of what was just typed.
	for i := 0; i < 12; i++ {
		if err := tmux.SendKey(ctx, request.target(), "Enter"); err != nil {
			return fmt.Errorf("reload --then: submit prompt: %w", err)
		}
		if err := options.Clock.Sleep(ctx, 150*time.Millisecond); err != nil {
			return err
		}
		// The second Enter is for a chat that swallowed the first; one that
		// shows the turn needs neither it nor the settle after it.
		if capture, err := tmux.CaptureScreen(ctx, request.target()); err == nil &&
			pfmcall.TurnTaken(request.Engine, baseline, capture, request.Then, false, false) {
			fmt.Fprintln(stderr, "then: follow-up delivered and submitted")
			return nil
		}
		if err := tmux.SendKey(ctx, request.target(), "Enter"); err != nil {
			return fmt.Errorf("reload --then: confirm prompt submit: %w", err)
		}
		if err := options.Clock.Sleep(ctx, 400*time.Millisecond); err != nil {
			return err
		}
		capture, err := tmux.CaptureScreen(ctx, request.target())
		if err != nil {
			return fmt.Errorf("reload --then: verify prompt submit: %w", err)
		}
		// Submitted text remains in pane scrollback. Only the active composer
		// decides whether Enter cleared it; scanning the whole capture would
		// report every successful submission as still pending.
		composer := composerText(capture)
		if !strings.Contains(squashSpace(composer), squashSpace(needle)) {
			fmt.Fprintln(stderr, "then: follow-up delivered and submitted")
			return nil
		}
	}
	if err := tmux.Display(
		ctx,
		request.SocketPath,
		request.Pane,
		"reload --then typed but submit unconfirmed — press Enter",
	); err != nil {
		return fmt.Errorf("reload --then: display unconfirmed submit: %w", err)
	}
	// Neither "submitted" nor "never typed" is true here: the prompt was
	// typed and Enter was sent 12 times, but the composer never cleared, so
	// delivery is unproven either way. Returning an error (not nil) routes
	// this through Run's failThen, which writes request.Then to
	// <sidDir>/<socket-basename>.then-failed so the operator can recover it
	// instead of it vanishing silently.
	return fmt.Errorf(
		"reload --then: prompt was typed into %q and Enter was sent 12 times, but the composer never cleared — submission is unproven; the prompt is being saved to %s.then-failed so it is not lost",
		request.Pane,
		filepath.Base(request.SocketPath),
	)
}
