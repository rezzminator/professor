package chatrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/schedule"
)

// FireSchedules is what pfm's timer runs: the stored schedules move over, then crosschat's `schedule
// ls` fires what is due. It fails for a schedule that could not move.
func (verbs Verbs) FireSchedules(ctx context.Context) error {
	server, err := verbs.connect(ctx)
	if err != nil {
		return err
	}
	defer server.close()
	moved := verbs.moveSchedules(ctx, server)
	_, _, err = listSchedules(ctx, server, map[string]any{flagJSON: true})
	return errors.Join(moved, err)
}

// errNotMoved is a move that left a stored schedule behind; each was already named.
var errNotMoved = errors.New("some stored schedules did not move to crosschat")

// moveSchedules hands every schedule still in pfm's table to crosschat, one by one under the fire
// lock: a row is deleted only after crosschat answered, and one it refuses stays and is named. A lock
// another pfm holds means it is moving them now.
func (verbs Verbs) moveSchedules(ctx context.Context, server *conn) (result error) {
	warn := func(err error) error {
		fmt.Fprintf(verbs.Warnings, "pfm: move schedules to crosschat: %v\n", err)
		return errNotMoved
	}
	values := verbs.Runtime.Paths
	unlock, held, err := schedule.TakeFireLock(values)
	if err != nil {
		return warn(err)
	}
	if !held {
		return nil
	}
	state := fleetdb.OpenSharedState(ctx, values)
	defer func() {
		if err := errors.Join(state.Close(), unlock()); err != nil {
			result = warn(err)
		}
	}()
	rows, err := state.Schedules(ctx)
	if err != nil {
		return warn(err)
	}
	marker := filepath.Join(filepath.Dir(values.StateDB), "schedule-move.json")
	for index := range rows {
		row := rows[index]
		if row.Once && !row.LastFired.IsZero() {
			continue // fired: only its picker mark is left
		}
		if err := verbs.moveSchedule(ctx, server, state, marker, row); err != nil {
			if ctx.Err() != nil { // pfm stopped waiting: the caller's next call says so once, the rows move later
				return errNotMoved
			}
			result = warn(fmt.Errorf("schedule pfm:%d (%s) stays: %w", row.ID, row.SessionID, err))
		}
	}
	return result
}

// moveMarker is written before a row's first `schedule set`: the schedules crosschat held then, so a
// move cut off between the set and the row's delete finds what it already set and sets it no more.
type moveMarker struct {
	ID     int64   `json:"id"`
	Before []int64 `json:"before"`
}

func (verbs Verbs) moveSchedule(
	ctx context.Context, server *conn, state *fleetdb.Store, markerPath string, row fleetdb.Schedule,
) error {
	held, _, err := listSchedules(ctx, server, map[string]any{flagJSON: true})
	if err != nil {
		return err
	}
	var marker moveMarker
	raw, err := os.ReadFile(markerPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return fmt.Errorf("read the move marker: %w", err)
	default:
		if err := json.Unmarshal(raw, &marker); err != nil {
			return fmt.Errorf("read the move marker %s: %w", markerPath, err)
		}
	}
	var set []ScheduleRow // what an earlier, cut off move of this row already set
	if marker.ID == row.ID {
		for index := range held {
			if other := &held[index]; !slices.Contains(marker.Before, other.ID) && other.Body == row.Prompt {
				set = append(set, *other)
			}
		}
	} else {
		marker = moveMarker{ID: row.ID}
		for index := range held {
			marker.Before = append(marker.Before, held[index].ID)
		}
		if raw, err = json.Marshal(marker); err != nil {
			return fmt.Errorf("write the move marker: %w", err)
		}
		if err := atomicfile.Write(markerPath, raw, 0o600); err != nil {
			return fmt.Errorf("write the move marker: %w", err)
		}
	}
	if len(set) > 0 { // another chat's new schedule with this prompt is not this row's
		own, err := verbs.resolved(ctx, server, row.SessionID)
		if err != nil {
			return err
		}
		mine := set[:0]
		for index := range set {
			to, err := verbs.resolved(ctx, server, set[index].To)
			if err != nil {
				return err
			}
			if to.ChatID == own.ChatID {
				mine = append(mine, set[index])
			}
		}
		set = mine
	}
	// An earlier move set it already when crosschat holds a new schedule of its kind with its prompt.
	if !slices.ContainsFunc(set, func(other ScheduleRow) bool { return (other.Every == "") == row.Once }) {
		chat, err := verbs.resolved(ctx, server, row.SessionID)
		if err != nil {
			return err
		}
		if _, err := act(ctx, server, setRequest(chat.address(), row, clock.Real.Now()), row.SessionID); err != nil {
			return err
		}
	}
	removed, err := state.RemoveSchedule(ctx, row.ID)
	if err != nil {
		return err
	}
	if !removed {
		return errors.New("its row is gone from pfm's table")
	}
	if err := os.Remove(markerPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the move marker: %w", err)
	}
	return nil
}
