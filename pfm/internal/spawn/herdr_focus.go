package spawn

import (
	"context"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/herdr"
)

// HerdrTerminalFocused reads whether terminal shows in the one pane Herdr has focused, the pane its attached
// clients show. A terminal the list lacks, or an entry without its focus field, is an error, never an
// unfocused pane.
func HerdrTerminalFocused(ctx context.Context, socket, terminal string) (bool, error) {
	panes, err := herdr.ListPanes(ctx, socket)
	if err != nil {
		return false, fmt.Errorf("list Herdr panes: %w", err)
	}
	for index := range panes {
		if panes[index].TerminalID != terminal {
			continue
		}
		if panes[index].Focused == nil {
			return false, fmt.Errorf("herdr pane.list does not say whether terminal %s is focused", terminal)
		}
		return *panes[index].Focused, nil
	}
	return false, fmt.Errorf("terminal %s is in no pane of Herdr's list", terminal)
}
