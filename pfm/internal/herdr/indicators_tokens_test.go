package herdr

import (
	"context"
	"testing"
)

func TestSpacesCarryTheirChatCount(t *testing.T) {
	herdr := &fakeIndicatorHerdr{
		panes: []*fakeTarget{
			{ID: "w1:p1", Workspace: "w1", Status: "idle", Agent: "claude"},
			{ID: "w1:p2", Workspace: "w1", Status: "working", Agent: "omp"},
			{ID: "w1:p3", Workspace: "w1", Status: "unknown"}, // a plain shell
			{ID: "w2:p1", Workspace: "w2", Status: "idle", Agent: "codex"},
			{ID: "w3:p1", Workspace: "w3", Status: "unknown"},
		},
		spaces: []*fakeTarget{
			{ID: "w1", Status: "working"}, {ID: "w2", Status: "idle"}, {ID: "w3", Status: "unknown"},
		},
	}
	painter, _, stderr := newTestPainter(t, herdr, phaseOn)
	check := func(step string, want ...string) {
		t.Helper()
		must(t, painter.run(context.Background()), step, stderr)
		got := make([]string, 0, len(herdr.spaces))
		for _, space := range herdr.spaces {
			got = append(got, space.Tokens[IndicatorChats])
		}
		eqSlice(t, got, want, "%s", step)
	}
	check("first paint", "2 chats", "1 chat", "")
	herdr.panes[1].Workspace = "w3" // moved
	herdr.panes[3].Agent = ""       // its chat ended, the shell stays
	herdr.panes[3].Status = "unknown"
	check("after a move and an end", "1 chat", "", "1 chat")
	must(t, painter.clear(context.Background()), "clear", stderr)
	for _, space := range herdr.spaces {
		if len(space.Tokens) != 0 {
			t.Errorf("space %s holds %v after the clear, want none", space.ID, space.Tokens)
		}
	}
}
