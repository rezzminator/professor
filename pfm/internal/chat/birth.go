package chat

import (
	"context"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/herdr/paint"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

type (
	callerKey struct{}
	placedKey struct{}
)

type birthCaller struct {
	door     string
	identity resolve.Identity
	err      error
	local    bool // identify the process running the door at placement (WithLocalCaller)
}

// WithCaller carries a request's caller, including a failed lookup, to its birth.
func WithCaller(ctx context.Context, door string, identity resolve.Identity, err error) context.Context {
	return context.WithValue(ctx, callerKey{}, birthCaller{door: door, identity: identity, err: err})
}

// BirthBackend places a birth that has no recorded host (placeChat).
func BirthBackend(ctx context.Context, door, requested string) (spawn.BackendChoice, error) {
	return placeChat(ctx, door, requested, "", false, nil)
}

// RevivePlace places a stored chat opened again through door; recorded is the Herdr server that last held it.
// The person's own terminal is door "picker"; any other is placed by the chat's host unless ctx carries a caller.
func RevivePlace(
	ctx context.Context, door, recorded string, runtime *pfmconfig.Runtime,
) (spawn.BackendChoice, error) {
	if door != "picker" {
		ctx = withoutCaller(ctx, door)
	}
	return placeChat(ctx, door, runtime.Config.Chat.Backend, recorded, true, runtime)
}

// placeChat is the one placement of every birth and revive: a placement the
// request already made is reused; otherwise the carried caller (with its door)
// or the local process, identified once with Codex seats, the chat's recorded
// Herdr host, whether it revives a stored chat and the Herdr server the
// door's environment names (WithHerdrServer, else this process's) decide
// through spawn.Place.
// A Herdr choice carries the scan of the fleet a new tab is filed under, run
// only when one is born.
func placeChat(
	ctx context.Context,
	door, requested, recorded string,
	revive bool,
	runtime *pfmconfig.Runtime,
) (spawn.BackendChoice, error) {
	if choice, placed := ctx.Value(placedKey{}).(spawn.BackendChoice); placed {
		return choice, nil
	}
	caller, carried := ctx.Value(callerKey{}).(birthCaller)
	if !carried || caller.local {
		caller.identity, caller.err = localCaller(ctx, runtime)
	}
	if caller.door != "" {
		door = caller.door
	}
	server, carried := ctx.Value(serverKey{}).(spawn.HerdrServer)
	if !carried {
		server = spawn.HerdrServerFrom(paths.OSEnv{})
	}
	choice, err := spawn.Place(ctx, door, requested, recorded, revive, caller.identity, caller.err, server)
	if choice.Backend == spawn.BackendHerdr {
		choice.Places = paint.PlacesFor(ctx, runtime)
	}
	return choice, err
}
