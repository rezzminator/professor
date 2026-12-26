package spawn

import (
	"context"
	"errors"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/place"
)

// InheritedSpace is the one inheritance of a new chat's space, asked by every door a new chat is born through
// before its first placement, and the fleet it is filed in: the space chosen, else that of the live chat holding
// the launching Herdr pane (choice.HerdrPane), else the launching pane's workspace when its label is a space's
// (place.Fleet.BirthSpace). Nothing is recorded: the chat has no id yet. A birth outside Herdr has neither, and a
// resume never asks: a resumed chat keeps its own recorded space. Its error is a warning the door prints, never a
// refused birth: the chat is born in its folder's place.
func InheritedSpace(
	ctx context.Context, values paths.Values, choice *BackendChoice, chosen string,
) (string, *place.Fleet, error) {
	if choice.Backend != BackendHerdr || choice.Places == nil {
		return "", nil, nil
	}
	space, fleet, err := filedSpace(ctx, values, choice, chosen)
	if err != nil {
		return "", nil, fmt.Errorf(
			"the chat is born in its folder's place, not in the space it was started from: %w",
			err,
		)
	}
	return space, fleet, nil
}

func filedSpace(
	ctx context.Context, values paths.Values, choice *BackendChoice, chosen string,
) (space string, fleet *place.Fleet, returnErr error) {
	fleet, err := choice.Places(ctx)
	if err != nil {
		return "", nil, fmt.Errorf("scan the fleet for the chat's space: %w", err)
	}
	state := fleetdb.OpenSharedState(ctx, values)
	defer func() { returnErr = errors.Join(returnErr, state.Close()) }()
	parent, workspace := "", ""
	if chosen == "" && choice.HerdrSocket != "" && choice.HerdrPane != "" {
		seat, _, err := state.SeatByPane(ctx, choice.HerdrSocket, choice.HerdrPane)
		if err != nil {
			return "", nil, fmt.Errorf("read the chat launching the chat: %w", err)
		}
		if parent = seat.SessionID; parent == "" {
			if workspace, err = herdr.PaneWorkspaceLabel(ctx, choice.HerdrSocket, choice.HerdrPane); err != nil {
				return "", nil, fmt.Errorf("read the workspace launching the chat: %w", err)
			}
		}
	}
	return fleet.BirthSpace(chosen, parent, workspace), fleet, nil
}
