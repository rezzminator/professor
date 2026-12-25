package reload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

var (
	// errThenNotShown: the composer never showed the follow-up alone, so no
	// Enter was pressed: a blind Enter would report a send that never landed,
	// or submit somebody else's draft.
	errThenNotShown = errors.New("the follow-up never rendered in the composer; refusing blind Enter")
	// errThenBesideDraft: the composer holds the follow-up beside text this
	// worker did not put there; an Enter would submit both.
	errThenBesideDraft = errors.New("the composer holds other text beside the follow-up; no Enter was pressed on it")
	// errThenNotSubmitted: the follow-up was seen in the composer, but no
	// Enter provably took it out.
	errThenNotSubmitted = errors.New("the composer never cleared after Enter; submission is unproven")
)

// sendThen puts the follow-up into the reborn chat's composer, proven empty in
// baseline, and proves it left as one submitted message.
//
// Claude takes it as typed keys. Codex takes ONE bracketed paste, as
// internal/spawn delivers a launch prompt: it turns every newline of a typed
// burst into a key of its own, so a multi-line follow-up sat in its composer
// as a draft and was never submitted as one message.
func sendThen(
	ctx context.Context, request Request, options Options, tmux Tmux, baseline string, stderr io.Writer,
) error {
	draft := thenDraft{
		text: request.Then, engine: request.Engine, pane: tmuxPane(request, tmux), clock: options.Clock, stderr: stderr,
	}
	put, press := tmux.SendLiteral, typedPresses
	if request.Engine == pfmengine.Codex {
		put, press = tmux.SendPaste, pastedPresses
	}
	if err := put(ctx, request.target(), request.Then); err != nil {
		return fmt.Errorf("reload --then: put the prompt into %q: %w", request.Pane, err)
	}
	hold, err := draft.awaitShown(ctx)
	if err != nil {
		return err
	}
	cause := errThenNotShown
	switch hold {
	case holdOurs:
		var submitted bool
		if submitted, hold, err = draft.submit(ctx, baseline, press); err != nil {
			return err
		}
		if submitted {
			fmt.Fprintln(stderr, "then: follow-up delivered and submitted")
			return nil
		}
		cause = errThenNotSubmitted
	case holdMixed:
		cause = errThenBesideDraft
	}
	fate := draft.takeBack(ctx, hold)
	if err := tmux.Display(
		ctx, request.SocketPath, request.Pane, "reload --then NOT submitted: "+fate.String(),
	); err != nil {
		return fmt.Errorf("reload --then: display unconfirmed submit: %w", err)
	}
	// An error routes this through Run's failThen, which saves request.Then to
	// {sidDir}/{socket base}.then-failed.
	return fmt.Errorf("reload --then: %w in %q; %s; the prompt is being saved to %s.then-failed so it is not lost",
		cause, request.Pane, fate, filepath.Base(request.SocketPath))
}

// thenFate is where a follow-up that was not submitted is now.
type thenFate int

const (
	// fateUnseen: no read shows it in the composer.
	fateUnseen thenFate = iota
	// fateCleared: this worker took it back out and saw the composer without it.
	fateCleared
	// fateLeft: it still stands in the composer.
	fateLeft
)

func (fate thenFate) String() string {
	switch fate {
	case fateCleared:
		return "it was taken back out of the composer"
	case fateLeft:
		return "it is still in the composer: send that copy or the saved one, never both"
	default:
		return "the composer does not show it: should it appear, delete it or the saved copy"
	}
}

// takeBack clears a follow-up that stands alone in the composer, so the saved
// copy is the only one. Text beside it is somebody's draft and is never touched.
func (draft thenDraft) takeBack(ctx context.Context, hold composerHold) thenFate {
	switch hold {
	case holdOurs, holdPart:
		cleared, err := draft.clear(ctx)
		if err != nil {
			fmt.Fprintf(draft.stderr, "pfm chat reload --then: take the prompt back out of the composer: %v\n", err)
		}
		if cleared {
			return fateCleared
		}
		return fateLeft
	case holdMixed:
		return fateLeft
	default:
		return fateUnseen
	}
}

// taken reports that screen shows the follow-up submitted as a turn.
func (draft thenDraft) taken(baseline, screen string) bool {
	return pfmcall.TurnTaken(draft.engine, baseline, screen, draft.text, false, false)
}
