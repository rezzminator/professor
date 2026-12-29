package kill

import (
	"context"
	"net"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// A pane binding outlives its chat's tmux server: the prune drops it, and keeps one whose server answers
// or whose pane the scan lists.
func TestPruneCodexPanesDropsTheBindingsWhoseServerIsGone(t *testing.T) {
	directory := testjail.ShortRoot(t)
	listener, err := net.Listen("unix", filepath.Join(directory, "cx-live"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	database, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	}()
	manager, err := New(database, Dependencies{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, socket := range []string{"cx-live", "cx-gone", "cx-listed"} {
		if _, _, err := manager.AdvanceCodexPane(ctx, socket, "%0", "thread-"+socket); err != nil {
			t.Fatal(err)
		}
	}
	if err := manager.PruneCodexPanes(ctx, directory, []gather.ProbePane{{Socket: "cx-listed"}}); err != nil {
		t.Fatal(err)
	}
	bindings, err := manager.CodexPaneBindings(ctx)
	want := []CodexPaneBinding{
		{Socket: "cx-live", PaneID: "%0", ThreadID: "thread-cx-live"},
		{Socket: "cx-listed", PaneID: "%0", ThreadID: "thread-cx-listed"},
	}
	if err != nil || !slices.Equal(bindings, want) {
		t.Fatalf("bindings = %+v, %v; want %+v", bindings, err, want)
	}
}
