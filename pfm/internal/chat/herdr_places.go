package chat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/place"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// HerdrPlaces scans the fleet the way Herdr placement files it: the rows and
// workbenches the picker's rail folds, read-only, and from no working
// directory, so a chat files under the same place wherever the command that
// places it runs. A nil runtime loads the machine's config, as every door must
// scan the same fleet. A seat or workbench the scan could not read is one of
// the fleet's Faults, never a chat that is not there.
func HerdrPlaces(ctx context.Context, runtime *pfmconfig.Runtime) (result *place.Fleet, returnErr error) {
	loaded, err := pfmconfig.RuntimeOrDefault(runtime)
	if err != nil {
		return nil, fmt.Errorf("herdr places: load runtime: %w", err)
	}
	database, err := store.Open(store.WithWarningWriter(io.Discard))
	if err != nil {
		return nil, fmt.Errorf("herdr places: open fleet database: %w", err)
	}
	defer func() {
		if err := database.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("herdr places: close fleet database: %w", err))
		}
	}()
	return placesOf(fleet.Scan(ctx, database, placesRequest(&loaded), io.Discard))
}

func placesRequest(runtime *pfmconfig.Runtime) fleet.Request {
	return fleet.Request{
		View: compose.DefaultView, ReadOnly: true, Workbenches: true, NoCurrentDir: true, Runtime: runtime,
	}
}

func placesOf(scan fleet.Result, err error) (*place.Fleet, error) {
	if err != nil {
		return nil, fmt.Errorf("herdr places: scan fleet: %w", err)
	}
	faults := slices.Clone(scan.Errors)
	for _, walk := range scan.Env.WorkbenchErrors {
		faults = append(faults, walk.Error())
	}
	return &place.Fleet{
		Rows:        scan.Output.Rows,
		ProjectDirs: scan.Output.ProjectDirs,
		Spaces:      scan.Output.Spaces,
		Home:        scan.Env.Paths.Home,
		Benches:     scan.Env.Workbenches,
		Faults:      faults,
	}, nil
}

// herdrPlacesFor is the seam a birth reads its places through: those ctx
// carries from its Enter's look, else HerdrPlaces on runtime.
func herdrPlacesFor(ctx context.Context, runtime *pfmconfig.Runtime) func(context.Context) (*place.Fleet, error) {
	if ahead, read := ctx.Value(placesKey{}).(func(context.Context) (*place.Fleet, error)); read {
		return ahead
	}
	return func(ctx context.Context) (*place.Fleet, error) { return HerdrPlaces(ctx, runtime) }
}

type (
	// placesKey holds the places an Enter reads ahead of the birth that files under them.
	placesKey struct{}
	// lookKey holds the look an Enter took at the live chats.
	lookKey struct{}
)

// WithLook is ctx whose open answers from look instead of scanning the fleet
// again. In a Herdr pane the places its birth files under are read from look
// now, beside the rest of the open; the caller waits for that read before it
// closes look's database.
func WithLook(ctx context.Context, look *fleet.Look, runtime *pfmconfig.Runtime) (context.Context, func()) {
	ctx = context.WithValue(ctx, lookKey{}, look)
	if resolve.CallerEnvironment().HerdrPane == "" {
		return ctx, func() {}
	}
	type read struct {
		places *place.Fleet
		err    error
	}
	done := make(chan read, 1)
	go func() {
		places, err := placesOf(look.Scan(ctx, placesRequest(runtime)))
		done <- read{places, err}
	}()
	places := sync.OnceValues(func() (*place.Fleet, error) {
		result := <-done
		return result.places, result.err
	})
	ahead := func(context.Context) (*place.Fleet, error) { return places() }
	return context.WithValue(ctx, placesKey{}, ahead), func() { _, _ = places() }
}

// HerdrPlacesEntry is `pfm internal herdr-places`, the startup hook of pfm's
// Herdr plugin: once a Herdr server starts, every live chat on it (the server
// HERDR_SOCKET_PATH names) moves into its place's workspace. With no Herdr
// socket it does nothing.
func HerdrPlacesEntry(stderr io.Writer, env paths.Env, runtime pfmconfig.Runtime) int {
	socket := resolve.CallerEnvironmentFrom(env).HerdrSocket
	if socket == "" {
		return 0
	}
	ctx := context.Background()
	places, err := HerdrPlaces(ctx, &runtime)
	if err == nil {
		err = spawn.ReconcileHerdr(ctx, runtime.Paths, socket, *places, "")
	}
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal herdr-places: %v\n", err)
		return 1
	}
	return 0
}
