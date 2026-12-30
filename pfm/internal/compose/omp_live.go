package compose

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// ompSessionRow renders one omp session as kind: its title, else its first
// prompt. Only a title is a name (StandInName). A session whose file could not
// be read is a row that says so.
func (current *composer) ompSessionRow(session *store.OMPSession, kind Kind) Row {
	row := Row{
		Kind:           kind,
		ID:             session.ID,
		Path:           session.Path,
		Name:           naming.DisplayName(session.Title, "", session.FirstPrompt),
		StandInName:    naming.DisplayName(session.Title, "", "") == "",
		UserNameKnown:  session.Fault == "",
		Project:        current.projects.of(session.Directory),
		CWD:            session.Directory,
		Size:           session.Size,
		PromptCount:    session.PromptCount,
		AssistantCount: session.AssistantCount,
		ActivityNS:     session.TimeUpdatedMS * int64(time.Millisecond),
	}
	if session.UserTitle {
		row.UserName = naming.DisplayName(session.Title, "", "")
	}
	if session.Fault != "" {
		row.Name = cmp.Or(row.Name, session.ID)
		row.BackendError = fmt.Sprintf("OMP ERROR %s: %s", session.Path, session.Fault)
	}
	return row
}

// liveOMPRows builds one row per om- pane gather found running an omp chat.
// A seat named by a session the index does not hold yet keeps that session's
// id, which the chat has from its start; one no session is known of answers to
// its socket, as an OpenCode seat does (liveOpenCodeRows).
func (current *composer) liveOMPRows() []Row {
	seats := current.input.Snapshot.OMP
	rows := make([]Row, 0, len(seats))
	for index := range seats {
		seat := &seats[index]
		pane, found := current.paneByTarget[targetKey(seat.Socket, seat.PaneID)]
		if !found {
			continue // a process with no pane in this snapshot is no live chat (liveCodexRows)
		}
		rows = append(rows, current.liveOMPRow(seat, &pane))
	}
	return rows
}

func (current *composer) liveOMPRow(seat *gather.LiveOMP, pane *gather.ProbePane) Row {
	row := Row{Kind: LiveOMP, ID: seat.Socket, Name: seat.Socket, StandInName: true}
	if seat.SessionID != "" {
		row.ID, row.Name = seat.SessionID, NewOMPName
		if session, found := current.ompByID[seat.SessionID]; found {
			row = current.ompSessionRow(session, LiveOMP)
			row.Name = cmp.Or(row.Name, NewOMPName)
		}
		current.applyOMPLaunch(&row, seat.SessionID)
		current.liveOMP[seat.SessionID] = struct{}{}
	}
	row.Socket = seat.Socket
	row.PaneID = seat.PaneID
	row.PanePIDs = []int{seat.PanePID}
	row.SessionName = pane.SessionName
	row.WindowName = pane.WindowName
	row.ServerCount = 1
	row.Attached = pane.Attached
	row.Here = seat.Socket == current.input.Options.CurrentSocket
	if row.CWD == "" {
		row.CWD = cmp.Or(seat.CWD, pane.CurrentPath)
		row.Project = current.projects.of(row.CWD)
	}
	if row.ActivityNS == 0 {
		row.ActivityNS = socketEpochNS(seat.Socket)
	}
	return row
}

// indexOMPSessions keys the omp sessions by id and lets each name its
// project's directory.
func (current *composer) indexOMPSessions(directories map[string]projectDir) {
	current.ompByID = make(map[string]*store.OMPSession, len(current.input.OMPSessions))
	for index := range current.input.OMPSessions {
		session := &current.input.OMPSessions[index]
		current.ompByID[session.ID] = session
		rememberProjectDir(
			current.projects, directories, session.Directory, session.TimeUpdatedMS*int64(time.Millisecond),
		)
	}
}

// addOMPResumeRows adds the row of every omp session no live seat claimed.
func (current *composer) addOMPResumeRows(output *Output) {
	for index := range current.input.OMPSessions {
		session := &current.input.OMPSessions[index]
		if _, live := current.liveOMP[session.ID]; live {
			continue
		}
		row := current.applyKill(current.ompSessionRow(session, ResumeOMP), pfmengine.OMP)
		current.applyOMPLaunch(&row, session.ID)
		countOmitted(row, &output.KilledCount, &output.SuppressedCount)
		if visibleInView(row, current.input.Options.View) {
			output.Rows = append(output.Rows, current.finalize(row))
		}
	}
}

// ShowsOMP reports whether the graph draws an omp chat.
func (graph CosmosGraph) ShowsOMP() bool {
	return slices.ContainsFunc(graph.Nodes, func(node CosmosNode) bool {
		return pfmengine.ID(node.Engine) == pfmengine.OMP
	})
}
