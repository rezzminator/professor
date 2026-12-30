package chat

import (
	"bytes"
	"context"
	"slices"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// An omp chat born with a name has no hook that labels its pane: the sync does, and leaves a label a user set.
func TestConvergeHerdrNamesLabelsThePaneOfAnOMPChatBornNamed(t *testing.T) {
	for label, want := range map[string][]string{"": {"BORN"}, "mine": nil} {
		t.Run("label "+label, func(t *testing.T) {
			testjail.Fleet(t)
			var labelled []string
			socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
				if value, code, ok := nativeChatProof(req, "w6:p3"); ok && req.Method != "pane.get" {
					return value, code
				}
				switch req.Method {
				case "pane.get":
					info := testjail.HerdrPaneInfo("w6:p3")
					info["pane"].(map[string]any)["label"] = label
					return info, ""
				case "pane.rename":
					labelled = append(labelled, "BORN")
					return map[string]any{"pane": map[string]any{"pane_id": "w6:p3", "label": "BORN"}}, ""
				case "agent.rename":
					return map[string]any{"agent": map[string]any{"pane_id": "w6:p3", "name": "born"}}, ""
				case "tab.get":
					return map[string]any{
						"type": "tab_info",
						"tab":  map[string]any{"tab_id": "w6:t1", "label": "BORN", "pane_count": 1},
					}, ""
				default:
					return nil, "unexpected_method"
				}
			})
			runtime, state, seat := nativeChatSeat(t, socket, "live")
			seat.Engine, seat.Name = string(pfmengine.OMP), "BORN"
			nativeChatHost(t, state, seat, true)
			db, err := store.Open()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			var stderr bytes.Buffer
			if !ConvergeHerdrNames(context.Background(), db, runtime.Paths, &stderr) {
				t.Fatalf("converge failed: %s", &stderr)
			}
			if !slices.Equal(labelled, want) {
				t.Fatalf("pane labelled %q; want %q", labelled, want)
			}
		})
	}
}
