package herdr

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Every pane of an endpoint, as listed and as the tab painter reads it, and one
// pane again right before its tab is renamed.

// ListPanes is one pane.list of the Herdr server at socket (SeatRequest), read
// by ParsePanes. A server that cannot answer, or answers malformed, is an
// error, never an empty list.
func ListPanes(ctx context.Context, socket string) ([]Pane, error) {
	body, err := SeatRequest(ctx, socket, "pane.list", struct{}{})
	if err != nil {
		return nil, err
	}
	return ParsePanes(body)
}

// TabPane is the producer's PaneInfo projection used for ownership checks and
// for naming an OpenCode window.
// Focused is a pointer so a missing mandatory field is not a false observation.
type TabPane struct {
	Pane      string          `json:"pane_id"`
	Terminal  string          `json:"terminal_id"`
	Workspace string          `json:"workspace_id"`
	Tab       string          `json:"tab_id"`
	Focused   *bool           `json:"focused"`
	Revision  uint64          `json:"revision"`
	Session   json.RawMessage `json:"agent_session"`
	State     string          `json:"agent_status"`
	// Agent is the engine Herdr detects in the pane or was reported, Title the
	// terminal title the pane's program wrote, Directory where it works.
	Agent     string `json:"agent"`
	Title     string `json:"terminal_title"`
	Directory string `json:"foreground_cwd"`
}

func (pane TabPane) valid() bool {
	return pane.Pane != "" && pane.Terminal != "" && pane.Workspace != "" && pane.Tab != "" && pane.Focused != nil
}

// IncompleteTabPanesError names the panes pane.list listed without a full
// identity. ReadTabPanes returns it beside every complete pane: a caller may
// paint those, but must not read a skipped pane as gone.
type IncompleteTabPanesError struct {
	Skipped []string
}

func (e *IncompleteTabPanesError) Error() string {
	quoted := make([]string, len(e.Skipped))
	for index, pane := range e.Skipped {
		quoted[index] = strconv.Quote(pane)
	}
	return "tab panes: incomplete PaneInfo for " + strings.Join(quoted, ", ")
}

// ReadTabPanes reads pane.list (ListPanes) and validates its identity fields
// at data entry. An incomplete pane is skipped and named in an
// IncompleteTabPanesError returned with the complete ones.
func ReadTabPanes(ctx context.Context, socket string) ([]TabPane, error) {
	listed, err := ListPanes(ctx, socket)
	if err != nil {
		return nil, fmt.Errorf("list tab panes: %w", err)
	}
	panes := make([]TabPane, 0, len(listed))
	var skipped []string
	for index := range listed {
		pane := &listed[index]
		tab := TabPane{
			Pane: pane.PaneID, Terminal: pane.TerminalID, Workspace: pane.WorkspaceID, Tab: pane.TabID,
			Focused: pane.Focused, Revision: pane.Revision, Session: pane.AgentSession, State: pane.AgentStatus,
			Agent: pane.Agent, Title: pane.TerminalTitle, Directory: pane.Directory(),
		}
		if !tab.valid() {
			skipped = append(skipped, tab.Pane)
			continue
		}
		panes = append(panes, tab)
	}
	if len(skipped) > 0 {
		return panes, &IncompleteTabPanesError{Skipped: skipped}
	}
	return panes, nil
}

func readTabPane(
	ctx context.Context,
	socket, pane string,
	call func(context.Context, string, ...[]byte) ([]json.RawMessage, error),
) (TabPane, error) {
	line, err := json.Marshal(
		request{ID: "pfm-tab-pane", Method: "pane.get", Params: map[string]string{"pane_id": pane}},
	)
	if err != nil {
		return TabPane{}, fmt.Errorf("encode tab pane: %w", err)
	}
	bodies, err := call(ctx, socket, line)
	if err != nil {
		return TabPane{}, err
	}
	if len(bodies) != 1 {
		return TabPane{}, fmt.Errorf("pane.get returned %d results", len(bodies))
	}
	var result struct {
		Type string  `json:"type"`
		Pane TabPane `json:"pane"`
	}
	if err := json.Unmarshal(bodies[0], &result); err != nil {
		return TabPane{}, fmt.Errorf("decode tab pane: %w", err)
	}
	if result.Type != paneInfoType || !result.Pane.valid() {
		return TabPane{}, fmt.Errorf("incomplete pane.get: %s", bodies[0])
	}
	return result.Pane, nil
}
