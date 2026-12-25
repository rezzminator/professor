package call

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestTargetLookOverUnreadableOwnersProvesNothing: a look that could not read
// the durable owners says so for every target, never that none owns it; over
// owners it read, a pane none of them holds is unowned.
func TestTargetLookOverUnreadableOwnersProvesNothing(t *testing.T) {
	root := testjail.Fleet(t)
	blocker := filepath.Join(root, "blocker")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, stateDB, want string }{
		{"unreadable", filepath.Join(blocker, "pfm.db"), "herdr ownership unproved: read durable owners: "},
		{"no owner", filepath.Join(root, "pfm.db"), errNoHerdrOwner.Error()},
	} {
		t.Run(test.name, func(t *testing.T) {
			state := fleetdb.OpenSharedState(t.Context(), paths.Values{StateDB: test.stateDB})
			look := NewTargetLook(t.Context(), state)
			for range 2 {
				target := Target{Backend: "herdr", SocketPath: "/fixture/herdr.sock", Pane: "w1:p1"}
				_, err := look.Prove(t.Context(), target)
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Errorf("Prove() error = %v, want %q", err, test.want)
				}
			}
			if err := state.Close(); err != nil && test.name != "unreadable" {
				t.Error(err)
			}
		})
	}
}
