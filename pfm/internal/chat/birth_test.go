package chat

import (
	"context"
	"errors"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

func TestBirthBackendHonorsRequestBoundary(t *testing.T) {
	failure := errors.New("caller read failed")
	for _, tc := range []struct {
		name     string
		identity resolve.Identity
		err      error
		backend  string
	}{
		{name: "outside", err: resolve.ErrNotInChat, backend: "tmux"},
		{name: "tmux", identity: resolve.Identity{Backend: "tmux"}, backend: "tmux"},
		{name: "native", identity: resolve.Identity{Backend: "herdr", SocketPath: "/h/herdr.sock", Pane: "wC:p24", HerdrWorkspace: "wC"}, backend: "herdr"},
		{name: "failed read", err: failure, backend: "tmux"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, recorder := obs.Test(t)
			ctx = WithCaller(ctx, "mcp.new", tc.identity, tc.err)
			// No Herdr server answers: a caller outside Herdr is hosted in tmux.
			down := func(context.Context, string) error { return herdr.ErrServerDown }
			ctx = WithHerdrServer(ctx, spawn.HerdrServer{Socket: "/env/herdr.sock", Up: down})
			choice, err := BirthBackend(ctx, "cli.new", "auto")
			if err != nil || choice.Backend != tc.backend {
				t.Fatalf("choice=%+v error=%v", choice, err)
			}
			records := recorder.Records()
			if len(records) != 1 {
				t.Fatalf("placement logs=%+v", records)
			}
			if door, _ := records[0].Field("door"); door != "mcp.new" {
				t.Fatalf("door=%v", door)
			}
		})
	}
}
