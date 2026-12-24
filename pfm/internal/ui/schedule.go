package ui

import (
	"fmt"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/compose"
)

// pinScheduleFiredRows emits every fired, visible row ahead of every other row
// (update and new-chat pins, project and name groups) in project-group order,
// flat: such a row never joins a name group. It pins from every place: a
// schedule exists to be seen, wherever its chat runs.
func (model *Model) pinScheduleFiredRows(pinned map[int]bool) {
	for _, group := range model.groups {
		for _, index := range group.indices {
			if model.rows[index].ScheduleFired && model.visibleInView(model.rows[index]) {
				model.order = append(model.order, index)
				pinned[index] = true
			}
		}
	}
}

// dismissal is the picker's schedule dismissal: the applier that clears one
// chat's flag, and, per key it cleared, the wall clock (unix ns) the clear
// finished at, while a refresh may still carry flags read before it.
type dismissal struct {
	apply func(compose.Row) error
	held  map[string]int64
}

// dismissed is dismiss for the key handler, which returns its model by value.
func (model Model) dismissed(row compose.Row) Model {
	model.dismiss(row)
	return model
}

// dismiss clears a fired schedule's flag without opening the chat: the row
// drops out of the top pin and back to its normal place, the cursor staying on it.
func (model *Model) dismiss(row compose.Row) {
	switch {
	case !row.ScheduleFired:
		model.killStatus = "dismiss refused — " + row.ShownName() + " has no fired schedule"
		return
	case model.dismissal.apply == nil:
		model.killStatus = "dismiss refused — this picker cannot clear schedules"
		return
	}
	if err := model.dismissal.apply(row); err != nil {
		model.killStatus = fmt.Sprintf("dismiss failed — %s: %v", row.ShownName(), err)
		return
	}
	key := compose.RowKey(row)
	for index := range model.rows {
		if compose.RowKey(model.rows[index]) == key {
			model.rows[index].ScheduleFired = false
		}
	}
	if model.dismissal.held == nil {
		model.dismissal.held = make(map[string]int64)
	}
	// Wall clock, as the picker stamps its schedule reads (Snapshot.SchedulesReadNS).
	model.dismissal.held[key] = clock.Real.Now().UnixNano()
	model.killStatus = "dismissed — " + row.ShownName()
	model.actionIndex = 0
	model.rebuild(key, model.cursor)
}

// settleDismissed keeps a dismissed row clear across a refresh whose flags
// were read before the clear (a parked picker's facts reread reuses the last
// scan's flags; a pass in flight read them before it). A refresh whose flags
// were read after the clear ends the hold and is trusted, a schedule that
// fired again included; so does one that no longer lists the row. rows is the
// refresh's own slice, shared with the stream's last pass: it is copied before
// a flag is cleared.
func (model *Model) settleDismissed(rows []compose.Row, readNS int64) []compose.Row {
	held := model.dismissal.held
	if len(held) == 0 {
		return rows
	}
	listed := make(map[string]bool, len(rows))
	copied := false
	for index := range rows {
		key := compose.RowKey(rows[index])
		listed[key] = true
		clearedNS, ok := held[key]
		switch {
		case !ok:
		case readNS > clearedNS:
			delete(held, key)
		case rows[index].ScheduleFired:
			if !copied {
				rows, copied = slices.Clone(rows), true
			}
			rows[index].ScheduleFired = false
		}
	}
	for key := range held {
		if !listed[key] {
			delete(held, key)
		}
	}
	return rows
}
