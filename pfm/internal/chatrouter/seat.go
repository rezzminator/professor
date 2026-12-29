package chatrouter

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// HerdrPane is the pane Herdr shows a terminal in and Herdr's state of the chat there.
type HerdrPane struct{ ID, State string }

// herdrPanes asks the Herdr server at socket which pane shows each terminal.
func herdrPanes(ctx context.Context, socket string) (map[string]HerdrPane, error) {
	panes, err := herdr.ReadTabPanes(ctx, socket)
	shown := make(map[string]HerdrPane, len(panes))
	for index := range panes {
		shown[panes[index].Terminal] = HerdrPane{ID: panes[index].Pane, State: panes[index].State}
	}
	return shown, err
}

// stateIn is a resting chat's state as its pane tells it: background agents and shells keep it at work, and a
// dialog of one blocks it, though its own turn has ended.
func (pane HerdrPane) stateIn(state string) string {
	resting := state == headless.StateIdle || state == headless.StateError
	if resting && (pane.State == headless.StateWorking || pane.State == headless.StateBlocked) {
		return pane.State
	}
	return state
}

// seat is seatOf with a Herdr chat's pane as Herdr shows it; a terminal Herdr cannot place keeps its own id.
func (verbs Verbs) seat(ctx context.Context, terminal string) chat.CallTarget {
	seat := seatOf(terminal)
	if seat.Backend != spawn.BackendHerdr || verbs.HerdrPanes == nil {
		return seat
	}
	panes, err := verbs.HerdrPanes(ctx, seat.SocketPath)
	if pane := panes[seat.Pane]; pane.ID != "" {
		seat.Pane = pane.ID
	} else if err != nil {
		fmt.Fprintf(verbs.Warnings, "pfm: name the Herdr pane of %s: %v\n", seat.Pane, err)
	}
	return seat
}

// tmuxPanes asks the tmux server at socket for every pane's session name and pid.
func tmuxPanes(ctx context.Context, socket string) (map[string]PaneFacts, error) {
	output, err := pfmtmux.Socket{}.Command(ctx, socket, "list-panes", "-a", "-F",
		"#{pane_id} #{pane_pid} #{session_name}").Output()
	if err != nil {
		return nil, fmt.Errorf("list the panes of %s: %w", socket, err)
	}
	panes := map[string]PaneFacts{}
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		id, rest, _ := strings.Cut(line, " ")
		rawPID, session, _ := strings.Cut(rest, " ")
		pid, err := strconv.Atoi(rawPID)
		if err != nil {
			return nil, fmt.Errorf("list the panes of %s: malformed line %q: %w", socket, line, err)
		}
		panes[id] = PaneFacts{Session: session, PID: pid}
	}
	return panes, nil
}
