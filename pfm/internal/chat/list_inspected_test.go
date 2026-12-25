package chat

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestListedHerdrRowReadsAsItDoesAlone: a row inspected from its listing's one
// look answers what an inspection of its own does, a pane no seat owns refused
// by both; rows inspected together each keep their own answer; a listing without a Herdr row takes no look.
func TestListedHerdrRowReadsAsItDoesAlone(t *testing.T) {
	testjail.Fleet(t)
	socket := herdrStatusSocket(
		t, `{"agent":{"pane_id":"w6:p3","agent_status":"working","terminal_id":"one","state_change_seq":4}}`,
	)
	tmux := newNativeLook(t.Context(), nil, []compose.Row{{Socket: "cc-1-2-3"}})
	if tmux != nil || tmux.close() != nil {
		t.Fatalf("a look for a tmux row alone = %v; want none", tmux)
	}
	look := newNativeLook(
		t.Context(),
		nil,
		[]compose.Row{{Socket: "cc-1-2-3"}, {Backend: "herdr", Socket: socket}},
	)
	if look == nil {
		t.Fatal("a look for a Herdr row = nil; want one")
	}
	for pane, want := range map[string]string{"w6:p3": headless.StateWorking, "w6:p9": ""} {
		chat := headless.Chat{Backend: "herdr", Socket: socket, Pane: pane, Engine: pfmengine.Claude, Live: true}
		listed, listedErr := statusFromHerdr(t.Context(), look, chat, headless.Status{})
		alone, aloneErr := statusFromHerdr(t.Context(), nil, chat, headless.Status{})
		if listed.State != want || listed.State != alone.State || (listedErr == nil) != (want != "") ||
			(listedErr == nil) != (aloneErr == nil) ||
			listedErr != nil && listedErr.Error() != aloneErr.Error() {
			t.Errorf("pane %s: listed %q, %v; alone %q, %v; want state %q",
				pane, listed.State, listedErr, alone.State, aloneErr, want)
		}
	}
	statuses, errs := inspectRows(t.Context(), nil, look, []compose.Row{
		{Kind: compose.LiveClaude, Backend: "herdr", Socket: socket, PaneID: "w6:p9"},
		{Kind: compose.LiveClaude, Backend: "herdr", Socket: socket, PaneID: "w6:p3"},
	}, time.Unix(1_800_000_000, 0))
	if errs[0] == nil || errs[1] != nil || statuses[0].State != "" || statuses[1].State != headless.StateWorking {
		t.Fatalf("rows of a missing and a working pane = %q, %v and %q, %v; want each its own answer",
			statuses[0].State, errs[0], statuses[1].State, errs[1])
	}
	if err := look.close(); err != nil {
		t.Fatal(err)
	}
	// A runtime that cannot load leaves each row to report it: no look, no panic.
	broken := filepath.Join(t.TempDir(), "pfm.config.json")
	if err := os.WriteFile(broken, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(paths.EnvConfig, broken)
	if unloaded := newNativeLook(t.Context(), nil, []compose.Row{{Backend: "herdr", Socket: socket}}); unloaded != nil {
		t.Fatalf("a look with a broken config = %v; want none", unloaded)
	}
}
