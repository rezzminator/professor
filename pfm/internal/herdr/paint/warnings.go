package paint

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

// tabDiagnostic is the writer naming err: lifecycle (tabLifecycle) for Herdr
// stalling past its deadline or a seat's row changing under its proof, both
// read afresh at the next tick, the painter's shutdown cancelling a read
// (tabCancelled), or a chat's tmux server that ended (gather.OnlyServerGone);
// warn for every other err.
func tabDiagnostic(warn, lifecycle io.Writer, err error) io.Writer {
	return tabLifecycle(warn, lifecycle, herdr.Stalled(err) || errors.Is(err, herdr.ErrOwnershipStale) ||
		tabCancelled(err) || gather.OnlyServerGone(err))
}

// tabShutdown is tabDiagnostic for a read whose deadline or other failure stays
// an error: lifecycle only for the painter's shutdown cancelling it.
func tabShutdown(warn, lifecycle io.Writer, err error) io.Writer {
	return tabLifecycle(warn, lifecycle, tabCancelled(err))
}

// tabCancelled reports whether the painter's shutdown cutting a read short is
// all that failed: every cause of err is context.Canceled.
func tabCancelled(err error) bool {
	return gather.EveryCause(err, func(cause error) bool { return errors.Is(cause, context.Canceled) })
}

// tabLifecycle is lifecycle (nil: the tick writer's lifecycle side when warn is
// one) for an expected outcome; warn otherwise, and when no lifecycle writer is
// there.
func tabLifecycle(warn, lifecycle io.Writer, expected bool) io.Writer {
	if ticks, ok := warn.(*tickWarnings); ok && lifecycle == nil {
		lifecycle = ticks.lifecycle()
	}
	if lifecycle == nil || !expected {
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
