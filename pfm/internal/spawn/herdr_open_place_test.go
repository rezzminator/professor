package spawn

import (
	"context"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// An open happens in the caller's pane only when the caller's workspace is
// the chat's place's, renamed to the place's label first when no workspace
// wears it and the caller's holds nothing but the place's; otherwise it opens
// in a new tab of the place's workspace. A chat filed under no place opens in
// place, asking Herdr nothing.
func TestHerdrOpensInPlaceOnlyInItsPlaceWorkspace(t *testing.T) {
	for _, test := range []struct {
		name       string
		workspaces [][3]any
		neighbour  string // the directory of the caller's neighbour pane wC:p4
		cwd        string
		space      string // the space the chat "sid1" is recorded in; "" for none
		inPlace    bool
		want       [][3]any
	}{
		{
			"the caller's workspace is the place's",
			[][3]any{{"wC", "orchard", 2}},
			"/fixture/fleet-desk",
			"/fixture/orchard", "", true,
			[][3]any{{"wC", "orchard", float64(2)}},
		},
		{
			"the place's workspace is another",
			[][3]any{{"wC", "orchard", 2}, {"wE", "fleet-desk", 1}},
			"/fixture/orchard",
			"/fixture/fleet-desk", "", false,
			[][3]any{{"wC", "orchard", float64(2)}, {"wE", "fleet-desk", float64(1)}},
		},
		{
			"no workspace wears the label and the caller's holds only the place's",
			[][3]any{{"wC", "scratch", 2}},
			"/fixture/fleet-desk/docs", "/fixture/fleet-desk", "", true,
			[][3]any{{"wC", "fleet-desk", float64(2)}},
		},
		{
			"no workspace wears the label and the caller's holds another place's",
			[][3]any{{"wC", "scratch", 2}},
			"/fixture/orchard", "/fixture/fleet-desk", "", false,
			[][3]any{{"wC", "scratch", float64(2)}},
		},
		{"a chat filed under no place", [][3]any{{"wC", "scratch", 2}}, "/fixture/orchard", "", "", true, nil},
		{
			"a spaced chat's space is another workspace than its folder's",
			[][3]any{{"wC", "orchard", 2}, {"wG", "glass", 1}},
			"/fixture/orchard",
			"/fixture/orchard", "glass", false,
			[][3]any{{"wC", "orchard", float64(2)}, {"wG", "glass", float64(1)}},
		},
		{
			"a spaced chat opened from its space's workspace",
			[][3]any{{"wC", "glass", 2}, {"wE", "fleet-desk", 1}},
			"/fixture/orchard",
			"/fixture/fleet-desk", "glass", true,
			[][3]any{{"wC", "glass", float64(2)}, {"wE", "fleet-desk", float64(1)}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			testjail.Fleet(t)
			values, err := paths.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			fake := &placeHerdr{
				workspaces: test.workspaces,
				panes:      map[string]string{"wC:p3": "term-caller", "wC:p4": "term-neighbour"},
				cwds:       map[string]string{"wC:p3": "/fixture/attic", "wC:p4": test.neighbour},
			}
			socket := servePlaceHerdr(t, fake)
			fleet := fleetDesk()
			if test.space != "" {
				fleet.Spaces = map[string]string{"sid1": test.space}
			}
			inPlace, err := HerdrOpensInPlace(context.Background(), values, BackendChoice{
				Backend: BackendHerdr, HerdrSocket: socket, HerdrPane: "wC:p3", HerdrWorkspace: "wC",
				Places: scanned(fleet),
			}, test.cwd, "sid1")
			if err != nil || inPlace != test.inPlace {
				t.Fatalf("HerdrOpensInPlace = %v, %v; want %v (calls %v)", inPlace, err, test.inPlace, fake.methods())
			}
			if test.want == nil {
				if calls := fake.methods(); len(calls) != 0 {
					t.Fatalf("an unplaced chat asked Herdr %v", calls)
				}
				return
			}
			if !reflect.DeepEqual(fake.listed(), test.want) {
				t.Fatalf("workspaces = %v, want %v (calls %v)", fake.listed(), test.want, fake.methods())
			}
			if _, created := fake.call("workspace.create"); created {
				t.Fatalf("an open decision created a workspace: %v", fake.methods())
			}
		})
	}
}
