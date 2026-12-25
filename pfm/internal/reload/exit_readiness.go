package reload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// exitIncomplete names the state a refused /exit leaves behind, because
// "chat left running" on its own hid the one that mattered: an exit dialog
// nobody confirmed, or a typed /exit nobody submitted, sits in front of the
// composer and the harness holds every queued prompt — cron heartbeats,
// injected steers — behind it until a human clears it. Whatever this worker
// put on the screen, it takes back off, and the error says whether that was
// seen to succeed.
func exitIncomplete(ctx context.Context, pane seatScreen, polls int) error {
	cause := fmt.Errorf("/exit did not complete after %d polls; chat left running", polls)
	capture, err := pane.capture(ctx)
	if err != nil {
		return errors.Join(
			cause,
			fmt.Errorf(
				"could not read what the pane shows now — an exit dialog or the typed /exit may still be there, clear it by hand: %w",
				err,
			),
		)
	}
	switch {
	case pfmcall.ExitDialogOpen(capture):
		return errors.Join(cause, dismissExitDialog(ctx, pane, "the exit dialog would not confirm"))
	case composerShowsExit(capture):
		if err := clearTypedExit(ctx, pane); err != nil {
			return errors.Join(cause, err)
		}
		return errors.Join(cause, errors.New("cleared the typed /exit from the composer"))
	case pfmcall.LastComposerLine(capture) == "":
		return errors.Join(
			cause,
			errors.New(
				"the pane shows no composer, no typed /exit and no exit dialog — whether the chat took the /exit "+
					"is unknown; attach it and look",
			),
		)
	}
	return errors.Join(
		cause,
		fmt.Errorf(
			"the pane shows neither the typed /exit nor an exit dialog (composer shows %q) — the chat took the "+
				"/exit and is still ending; when it ends, its pane and server go with it, unrespawned",
			pfmcall.ComposerDraftText(capture),
		),
	)
}

// dismissExitDialog presses Esc on the open exit dialog — its Stay — and
// returns what came of it as an error to join, opened by what.
func dismissExitDialog(ctx context.Context, pane seatScreen, what string) error {
	if err := pane.key(ctx, "Escape"); err != nil {
		return fmt.Errorf("%s and could NOT be dismissed — press Esc in the pane by hand: %w", what, err)
	}
	capture, err := pane.capture(ctx)
	if err != nil {
		return fmt.Errorf("sent Esc to the exit dialog but could not confirm it closed: %w", err)
	}
	if pfmcall.ExitDialogOpen(capture) {
		return fmt.Errorf("%s and did not close on Esc — press Esc in the pane by hand", what)
	}
	return fmt.Errorf("%s; dismissed it (Esc)", what)
}

// exitDialogSubtitle heads the item list of Claude Code's background-work exit
// dialog; each item below it reads "{kind} · {detail}" ("subagent · …",
// "shell · …", "scheduled task · …"), and its numbered options close the list.
const exitDialogSubtitle = "The following will stop when you exit:"

// exitDialogCarried is the one item kind a reboot loses nothing of: the
// reload carries the session's scheduled tasks onto the reborn chat
// (carrySchedules).
const exitDialogCarried = "scheduled task"

var exitDialogOption = lazyregexp.MustCompile(`^(❯\s*)?\d+\.\s`)

// exitDialogLoss lists the items of the open exit dialog that die with the
// chat: every one but a scheduled task. A list it cannot read whole — no
// subtitle, no item, a line with no kind (wrapped, or an overflow count) —
// counts as loss, so an unread dialog refuses rather than guesses.
func exitDialogLoss(capture string) []string {
	lines := strings.Split(capture, "\n")
	start := -1
	for index, line := range lines {
		if strings.Contains(line, exitDialogSubtitle) {
			start = index + 1
		}
	}
	if start < 0 {
		return []string{"background work the dialog does not list"}
	}
	var loss []string
	items := 0
	for _, line := range lines[start:] {
		item := strings.Trim(line, " \t│")
		if exitDialogOption.MatchString(item) {
			break
		}
		if item == "" {
			continue
		}
		items++
		if kind, _, _ := strings.Cut(item, " · "); kind != exitDialogCarried {
			loss = append(loss, item)
		}
	}
	if items == 0 {
		return []string{"background work the dialog does not list"}
	}
	return loss
}

// exitRefusedError is a reload refused at the exit dialog: the chat runs on
// with the work it listed.
type exitRefusedError struct {
	loss []string
	then bool
}

func (refused exitRefusedError) Error() string {
	message := "reload REFUSED — exiting would stop running work: " + strings.Join(refused.loss, "; ") +
		" — the chat is left running; reload again once it finishes, or type /pfm:reload --force in it to stop it"
	if refused.then {
		message += "; the --then prompt was discarded, not sent"
	}
	return message
}

// answerExitDialog decides the exit dialog /exit opened over background work.
// Work only a scheduled task holds goes with the chat and comes back with the
// reboot: nil, press Enter. Any other item refuses the reload unless the
// request carries --force: the dialog is dismissed, never confirmed, and the
// chat left running. seen keeps the confirmation to one log line.
func answerExitDialog(
	ctx context.Context, pane seatScreen, capture string, request Request, seen *bool, stderr io.Writer,
) error {
	loss := exitDialogLoss(capture)
	if len(loss) > 0 && !request.Force {
		refused := exitRefusedError{loss: loss, then: request.Then != ""}
		return errors.Join(refused, dismissExitDialog(ctx, pane, "did not confirm the exit dialog"))
	}
	if !*seen {
		*seen = true
		stops := "only scheduled tasks, which the reboot carries"
		if len(loss) > 0 {
			stops = "--force stops " + strings.Join(loss, "; ")
		}
		fmt.Fprintf(stderr, "pfm chat reload: confirming the exit dialog — %s\n", stops)
	}
	return nil
}
