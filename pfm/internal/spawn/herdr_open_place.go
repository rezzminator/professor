package spawn

import (
	"context"
	"errors"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// HerdrOpensInPlace decides, by the decision the reconcile makes
// (placementOf), where an open of the chat id, which runs in cwd, asked from the
// caller's own Herdr pane (choice), happens: in that pane when its workspace
// is the chat's place's — renamed to the place's label first when no
// workspace carries it and the caller's holds nothing but the place's chats
// and shells — else in a new tab of the place's workspace. It decides and
// renames under the socket's placement lock.
func HerdrOpensInPlace(
	ctx context.Context,
	values paths.Values,
	choice BackendChoice,
	cwd, id string,
) (inPlace bool, returnErr error) {
	if choice.Places == nil {
		return false, errors.New("herdr open has no fleet places to file the chat under")
	}
	fleet, err := choice.Places(ctx)
	if err != nil {
		return false, fmt.Errorf("scan the fleet's places: %w", err)
	}
	target := fleet.Of(cwd, id)
	if target.Root == "" {
		// A chat filed under no place has no workspace of its own to open in.
		return true, nil
	}
	socket := choice.HerdrSocket
	unlock, err := lockHerdrPlaces(ctx, values, socket)
	if err != nil {
		return false, err
	}
	defer func() { returnErr = errors.Join(returnErr, unlock()) }()
	listed, err := listHerdrWorkspaces(ctx, socket)
	if err != nil {
		return false, err
	}
	placement, err := listed.placementOf(ctx, socket, *fleet, target, choice.HerdrWorkspace, choice.HerdrPane)
	if err != nil {
		return false, err
	}
	if placement.rename != "" {
		return true, listed.rename(ctx, socket, placement.rename, target.Label)
	}
	return !placement.move, nil
}
