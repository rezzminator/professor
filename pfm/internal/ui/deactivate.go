package ui

import (
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// deactivate stops a live chat and leaves the cursor on the conversation just
// deactivated: its row stays in place as the resumable row it becomes, so Enter
// resumes it rather than the neighbour that would slide under the cursor.
func (model *Model) deactivate(row compose.Row) {
	if model.applyDeactivate == nil {
		model.killStatus = "deactive refused — this picker cannot stop chats"
		return
	}
	if err := model.applyDeactivate(row); err != nil {
		model.killStatus = fmt.Sprintf("deactive failed — %s: %v", row.ShownName(), err)
		return
	}
	model.deactivatedSockets[compose.LiveSeatKey(row)] = true
	model.killStatus = "deactivated — " + row.ShownName() + " — ready to resume"
	key := compose.RowKey(row)
	fallback := model.cursor
	// A split window with no conversation id has nothing to resume and goes.
	resumable := row.ID != "" && row.Kind != compose.LiveSplit
	demoted := deactivatedRow(row)
	if resumable {
		model.deactivatedRows[compose.LiveSeatKey(row)] = demoted
		if row.Backend == spawn.BackendHerdr {
			model.nativeEndSeats[compose.LiveSeatKey(row)] = true
		}
	}
	kept := model.rows[:0]
	for index := range model.rows {
		candidate := &model.rows[index]
		if compose.RowKey(*candidate) != key {
			kept = append(kept, *candidate)
		} else if resumable {
			kept = append(kept, demoted)
		}
	}
	model.rows = kept
	model.actionIndex = 0
	if resumable {
		model.rebuild(key, fallback)
		return
	}
	model.rebuild("", fallback)
}

// deactivatedRow is the row of a conversation whose live seat was just
// stopped: the resumable kind of its own engine, with every live-seat address
// cleared — the shape a real roster gives it once the seat is gone.
func deactivatedRow(row compose.Row) compose.Row {
	row.Kind = compose.ResumeKindFor(row.Kind)
	row.Backend = ""
	row.SeatID = ""
	row.Socket = ""
	row.PaneID = ""
	row.SessionName = ""
	row.WindowName = ""
	return row
}

// nativeEndPending reports whether row is the resumable row of a native seat
// this picker deactivated while the roster still lists that seat live: the
// native stop only scheduled a detached end worker, so a resume now would
// start the conversation again beside its still-running engine.
func (model *Model) nativeEndPending(row compose.Row) bool {
	if row.Kind.IsLiveSeat() {
		return false
	}
	key := compose.RowKey(row)
	for seat := range model.nativeEndSeats {
		if model.deactivatedSockets[seat] && compose.RowKey(model.deactivatedRows[seat]) == key {
			return true
		}
	}
	return false
}

// settleDeactivated applies the picker's deactivations to a refresh's rows: a
// seat the roster no longer lists live is forgotten, and a stale live row of a
// deactivated seat is replaced by the resumable row it became (unless the
// snapshot already carries that conversation's row), so a refresh neither
// revives the stopped pane nor moves the cursor off its conversation. It
// reports whether it changed the rows.
func (model *Model) settleDeactivated(rows []compose.Row) ([]compose.Row, bool) {
	rows, ended := model.dropEndedBooting(rows)
	if len(model.deactivatedSockets) == 0 {
		return rows, ended
	}
	live := trackedChatSockets(rows)
	for socket := range model.deactivatedSockets {
		if !live[socket] {
			delete(model.deactivatedSockets, socket)
			delete(model.deactivatedRows, socket)
			delete(model.nativeEndSeats, socket)
		}
	}
	present := make(map[string]bool, len(rows))
	for index := range rows {
		if !rows[index].Kind.IsLiveSeat() {
			present[compose.RowKey(rows[index])] = true
		}
	}
	adjusted := false
	settled := make([]compose.Row, 0, len(rows))
	for index := range rows {
		row := &rows[index]
		if row.Kind.IsLiveSeat() && model.deactivatedSockets[compose.LiveSeatKey(*row)] {
			adjusted = true
			demoted, kept := model.deactivatedRows[compose.LiveSeatKey(*row)]
			if kept && !present[compose.RowKey(demoted)] {
				present[compose.RowKey(demoted)] = true
				settled = append(settled, demoted)
			}
			continue
		}
		settled = append(settled, *row)
	}
	return settled, adjusted || ended
}

// endBooting ends a chat stuck at a startup prompt (folder trust, MCP
// approval), the row that never settles into an identity. The kill carries
// its tmux address and NO id, so kill.Manager closes the pane through the
// exit finisher and records nothing: there is no chat to hide or unkill, so
// the hidden count stays and the row only leaves this picker's list. A Herdr
// booting row is an unknown engine's error row, with no tmux pane to close.
func (model *Model) endBooting(row compose.Row, fallback int) {
	if !bootingEndable(row) {
		model.killStatus = "⌃X refused — " + row.ShownName() + " is still booting and has no pane to close yet"
		return
	}
	if model.applyKill == nil {
		model.killStatus = "⌃X refused — this picker cannot write kills"
		return
	}
	change := KillChange{
		Engine: rowEngine(row.Kind),
		Killed: true,
		Socket: row.Socket,
		PaneID: row.PaneID,
		Live:   true,
		Name:   row.ShownName(),
	}
	if err := model.applyKill(change); err != nil {
		model.killStatus = fmt.Sprintf("⌃X failed — %s: %v", row.ShownName(), err)
		return
	}
	model.killStatus = "ended — " + row.ShownName()
	model.endedBooting[endedBootingKey(row)] = true
	model.rows, _ = model.dropEndedBooting(model.rows)
	model.rebuild("", fallback)
}

// bootingEndable reports whether ⌃X can end row, a booting row: it has a tmux
// pane to close by address. The dossier and the footer read it too, so neither
// offers an end that endBooting would refuse, nor dims one it would run.
func bootingEndable(row compose.Row) bool {
	return row.Socket != "" && row.PaneID != "" && !compose.NativeHerdr(row)
}

// dropEndedBooting removes the booting rows this picker ended: the pane
// takes seconds to close, and a rescan meanwhile still reports its socket.
// It reports whether it removed any.
func (model *Model) dropEndedBooting(rows []compose.Row) ([]compose.Row, bool) {
	if len(model.endedBooting) == 0 {
		return rows, false
	}
	kept := make([]compose.Row, 0, len(rows))
	for index := range rows {
		if rows[index].Kind != compose.Booting || !model.endedBooting[endedBootingKey(rows[index])] {
			kept = append(kept, rows[index])
		}
	}
	return kept, len(kept) != len(rows)
}

func endedBootingKey(row compose.Row) string {
	return row.Socket + "\x00" + row.PaneID
}
