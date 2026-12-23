package hookentry

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/tmux"
)

// runTmuxForHerdr runs a herdr-state verb's tmux command (its pane listing
// goes through gather.ProbePanes). A
// server that does not run is gather.ErrServerGone, in tmux's own words
// (gather.ServerGoneText): the seat is gone, which is how a chat ends. Every
// other failure (no answer in time, permission denied, a missing session)
// stays a failure.
func runTmuxForHerdr(ctx context.Context, socket string, args ...string) (string, error) {
	var stderr strings.Builder
	command := tmux.Exec(ctx, "", socket, args...)
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		reason := strings.TrimSpace(stderr.String())
		if gather.ServerGoneText(reason) {
			err = gather.ErrServerGone
		}
		return "", fmt.Errorf("tmux %s: %w: %s", strings.Join(args, " "), err, reason)
	}
	return string(output), nil
}

// withoutSeatGone is err less every joined failure that is only a gone seat:
// nil when nothing else failed, since a gone seat has nothing to report to and
// nothing to repair.
func withoutSeatGone(err error) error {
	if gather.OnlyServerGone(err) {
		return nil
	}
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok || !seatGone(err) {
		return err
	}
	var rest []error
	for _, one := range joined.Unwrap() {
		rest = append(rest, withoutSeatGone(one))
	}
	return errors.Join(rest...)
}

// seatGone reports whether a gone seat is among err's causes;
// gather.OnlyServerGone, whether it is the only one.
func seatGone(err error) bool { return errors.Is(err, gather.ErrServerGone) }
