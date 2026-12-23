package chat

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
)

// tabIndicatorWarnings persists each diagnostic in the tab-status log: an
// error row, or an INFO row when info (an expected lifecycle outcome).
type tabIndicatorWarnings struct {
	dir    string
	stderr io.Writer
	info   bool
}

func (writer tabIndicatorWarnings) Write(body []byte) (int, error) {
	if writer.stderr != nil {
		if _, err := writer.stderr.Write(body); err != nil {
			return 0, fmt.Errorf("write tab diagnostic: %w", err)
		}
	}
	appendRow := herdr.AppendError
	if writer.info {
		appendRow = herdr.AppendInfo
	}
	if err := appendRow(writer.dir, "tab-status", clock.Real.Now(), string(body)); err != nil {
		return 0, fmt.Errorf("persist tab diagnostic: %w", err)
	}
	return len(body), nil
}

// tabDiagnostic is the writer naming err: lifecycle (nil: the tick writer's
// lifecycle side when warn is one) for Herdr stalling past its deadline or a
// seat's row changing under its proof, both read afresh at the next tick, the
// painter's shutdown cancelling a read, or a chat's tmux server that ended
// (gather.OnlyServerGone);
// warn for every other err, and when no lifecycle writer is there.
func tabDiagnostic(warn, lifecycle io.Writer, err error) io.Writer {
	if ticks, ok := warn.(*tickWarnings); ok && lifecycle == nil {
		lifecycle = ticks.lifecycle()
	}
	// context.Canceled is the painter's own shutdown cutting a read short.
	if lifecycle == nil ||
		!herdr.Stalled(err) && !errors.Is(err, herdr.ErrOwnershipStale) && !errors.Is(err, context.Canceled) &&
			!gather.OnlyServerGone(err) {
		return warn
	}
	return lifecycle
}

// tabGone is a painted tab's failed proof read: a chat whose tmux server ended
// is named once (tabDiagnostic) and owns no tab; any other err is returned.
func (reader *tabViewReader) tabGone(target headless.Chat, err error) error {
	if !gather.OnlyServerGone(err) {
		return err
	}
	out := tabDiagnostic(reader.warn, reader.lifecycle, err)
	if _, writeErr := fmt.Fprintf(out, "Herdr tab status of %s: %v\n", target.ID, err); writeErr != nil {
		return fmt.Errorf("persist ended tab chat: %w", errors.Join(err, writeErr))
	}
	return nil
}
