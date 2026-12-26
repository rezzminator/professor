package headless

import "github.com/rezzminator/professor/pfm/internal/compose"

// FromRow is a composed row in the shape every verb operates on.
func FromRow(row compose.Row) Chat {
	return Chat{
		Backend: row.Backend, SeatID: row.SeatID, HerdrWorkspace: row.HerdrWorkspace,
		Name:    row.Name,
		ID:      row.ID,
		Engine:  compose.EngineForKind(row.Kind),
		Path:    row.Path,
		CWD:     row.CWD,
		Socket:  row.Socket,
		Session: row.SessionName,
		Pane:    row.PaneID,
		Live:    RowLive(row),
		PanePID: panePID(row.PanePIDs),
	}
}

// RowLive is the one liveness of a composed row to the verbs and the roster:
// an addressable kind the user has not killed.
func RowLive(row compose.Row) bool {
	return row.Kind.IsAddressable() && !row.Killed
}

// panePID is a row's one pane root, or 0 when it has none or several.
func panePID(pids []int) int {
	if len(pids) != 1 {
		return 0
	}
	return pids[0]
}
