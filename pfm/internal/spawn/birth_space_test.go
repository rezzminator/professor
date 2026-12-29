package spawn

import (
	"context"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// A new chat inherits the space it was started under, the launching chat's,
// or the launching shell's space workspace; one started from a folder place's workspace or a chat with no space
// is born in its folder's place as before.
func TestInheritedSpaceIsWhereTheChatWasStarted(t *testing.T) {
	for _, test := range []struct {
		name, pane, chosen string
		parent             string // the session of the live chat holding pane; "" for a shell
		space              string
	}{
		{name: "a shell in a space's workspace", pane: "wG:p3", space: "glass"},
		{name: "a shell in a folder place's workspace", pane: "wF:p3"},
		{name: "a chat in a space", pane: "wF:p5", parent: "in-glass", space: "glass"},
		{name: "a chat with no space in a space's workspace", pane: "wG:p5", parent: "plain"},
		{name: "the space chosen in the picker", pane: "wF:p3", chosen: "glass", space: "glass"},
	} {
		t.Run(test.name, func(t *testing.T) {
			testjail.Fleet(t)
			values, err := paths.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			fake := &placeHerdr{
				workspaces: [][3]any{{"wF", "orchard", 2}, {"wE", "fleet-desk", 1}, {"wG", "glass", 2}},
				panes:      map[string]string{test.pane: "term-launch"},
			}
			socket := servePlaceHerdr(t, fake)
			state := fleetdb.OpenSharedState(context.Background(), values)
			t.Cleanup(func() { _ = state.Close() })
			if test.parent != "" {
				if err := state.PutSeat(context.Background(), fleetdb.Seat{
					SeatID: "launching", SessionID: test.parent, Engine: "cc", Backend: BackendHerdr, State: "live",
					HerdrSocket: socket, HerdrPane: test.pane,
				}); err != nil {
					t.Fatal(err)
				}
			}
			fleet := fleetDesk()
			fleet.Spaces = map[string]string{"in-glass": "glass"}
			choice := BackendChoice{
				Backend: BackendHerdr, HerdrSocket: socket, HerdrPane: test.pane, Places: scanned(fleet),
			}
			space, filed, err := InheritedSpace(context.Background(), values, &choice, test.chosen)
			recorded, readErr := state.Spaces(context.Background())
			if err != nil || readErr != nil || space != test.space || len(recorded) != 0 {
				t.Fatalf("InheritedSpace = %q, %v; want %q; recorded %v, %v, want none",
					space, err, test.space, recorded, readErr)
			}
			if filed == nil || filed.Spaces["in-glass"] != "glass" {
				t.Fatalf("the chat is filed in %+v, want the fleet scanned", filed)
			}
		})
	}
}
