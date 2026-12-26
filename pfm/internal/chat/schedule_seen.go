package chat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// markSchedulesSeen clears the unseen-schedule flag of a chat a human is now
// opening. A failed clear is reported and the open proceeds: the chat is
// already open, and the flag stays visible as a still-marked row.
func markSchedulesSeen(ctx context.Context, values paths.Values, row *compose.Row, stderr io.Writer) {
	if err := ClearSchedulesSeen(ctx, values, row); err != nil {
		fmt.Fprintf(stderr, "pfm chat open: %v\n", err)
	}
}

// OpenedKey prefixes, before a session id, the shared state's record of when that chat was last
// opened: `chat schedule ls` marks a fire after it unseen.
const OpenedKey = "chat_opened:"

// ClearSchedulesSeen clears the unseen-schedule flag of row and of its newest
// continued segment, returning every failure; it is the one door both an open
// and the picker's dismiss clear through.
func ClearSchedulesSeen(ctx context.Context, values paths.Values, row *compose.Row) (err error) {
	// A continued native seat's schedules were carried onto its newest segment.
	ids := []string{row.ID, compose.ContinuedSegment(row)}
	if ids[0] == "" && ids[1] == "" {
		return nil
	}
	state := fleetdb.OpenSharedState(ctx, values)
	defer func() {
		if closeErr := state.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close shared state: %w", closeErr))
		}
	}()
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, clearErr := state.ClearScheduleUnseen(ctx, id); clearErr != nil {
			err = errors.Join(err, fmt.Errorf("clear schedule flag of %s: %w", id, clearErr))
		}
		now := clock.Real.Now().UnixNano()
		if setErr := state.SetMeta(ctx, OpenedKey+id, strconv.FormatInt(now, 10), now); setErr != nil {
			err = errors.Join(err, fmt.Errorf("record the opening of %s: %w", id, setErr))
		}
	}
	return err
}
