package gather

import (
	"fmt"
	"slices"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// DetectOMP maps running omp chats onto the om- panes that host them. A pane
// qualifies only when its socket carries omp's registered prefix and its
// process tree runs omp with a chat on screen. A chat whose session nothing
// names is still a live seat; it answers to its socket. warnings name each
// probe that could not run for such a seat.
func DetectOMP(
	proc ProcFS, roots []string, panes []ProbePane, sessions []OMPSession, binaries ...string,
) (seats []LiveOMP, warnings []string, err error) {
	cmdlines, err := processCmdlines(proc)
	if err != nil {
		return nil, nil, fmt.Errorf("list processes for omp scan: %w", err)
	}
	seats, warnings = detectOMPFrom(cmdlines, proc, roots, panes, sessions, binaries...)
	return seats, warnings, nil
}

// detectOMPFrom is DetectOMP over an already-fetched pid->cmdline snapshot —
// see processCmdlines.
func detectOMPFrom(
	cmdlines map[int][]string,
	proc ProcFS,
	roots []string,
	panes []ProbePane,
	sessions []OMPSession,
	binaries ...string,
) (seats []LiveOMP, warnings []string) {
	paneByPID := panesByPID(enginePanes(panes, pfmengine.OMP))
	if len(paneByPID) == 0 {
		return nil, nil
	}
	chat := func(pid int) bool {
		argv := cmdlines[pid]
		return IsOMPCommand(argv, binaries...) && pfmengine.OMPOpensScreen(argv[1:])
	}
	names := newOMPNames(roots, sessions)
	claimed := make(map[string]struct{}, len(paneByPID))
	for _, pid := range sortedPIDs(cmdlines) {
		if !chat(pid) {
			continue
		}
		pane, found := paneForProcess(proc, pid, paneByPID)
		// An omp under the pane's own omp was started by one of its tools.
		if !found || hasPaneAncestor(proc, pid, pane.PID, chat) {
			continue
		}
		key := pane.Socket + "\x00" + pane.PaneID
		if _, duplicate := claimed[key]; duplicate {
			continue
		}
		claimed[key] = struct{}{}
		id, err := names.identify(proc, pid, cmdlines[pid], pane.TTY)
		if id == "" && err != nil {
			warnings = append(warnings, fmt.Sprintf(
				"omp chat in pane %s on %s: its session could not be read: %v", pane.PaneID, pane.Socket, err,
			))
		}
		seats = append(seats, LiveOMP{
			Socket:      pane.Socket,
			SessionName: pane.SessionName,
			PaneID:      pane.PaneID,
			PID:         pid,
			PanePID:     pane.PID,
			CWD:         pane.CurrentPath,
			PaneTitle:   pane.PaneTitle,
			SessionID:   id,
		})
	}
	slices.SortFunc(seats, func(left, right LiveOMP) int {
		return strings.Compare(left.Socket+"\x00"+left.PaneID, right.Socket+"\x00"+right.PaneID)
	})
	return seats, warnings
}

// enginePanes keeps only the panes whose socket belongs to engine id.
func enginePanes(panes []ProbePane, id pfmengine.ID) []ProbePane {
	kept := make([]ProbePane, 0, len(panes))
	for index := range panes {
		if owner, known := pfmengine.FromSocket(panes[index].Socket); known && owner == id {
			kept = append(kept, panes[index])
		}
	}
	return kept
}

// IsOMPCommand reports whether an argv belongs to an omp process, one of its
// own workers included (engine.OMPOpensScreen tells a chat apart).
func IsOMPCommand(cmdline []string, binaries ...string) bool {
	return pfmengine.MatchCommand(pfmengine.OMP, cmdline, false, binaries...)
}
