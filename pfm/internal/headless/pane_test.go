package headless

import (
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

const (
	openCodeIdlePane = "  Build · claude-sonnet-4-5\n  0 tokens\n┃\n\n" +
		"                                   tab agents  ctrl+p commands    • OpenCode 1.18.18\n"
	openCodeBusyPane = "  Build · claude-sonnet-4-5\n  0 tokens\n┃\n\n" +
		"   ⬝■■■■■■⬝  esc interrupt                  tab agents  ctrl+p commands    • OpenCode 1.18.18\n"
)

// A live chat Inspect cannot judge from a transcript — OpenCode has none at
// all, and a fresh Claude or Codex seat has one with no turn in it — used to
// be reported "working" unconditionally, i.e. an empty prompt described as a
// chat mid-answer. Its own screen is the evidence.
func TestPaneStateDecidesALiveChatInspectCannotJudge(t *testing.T) {
	tests := []struct {
		name    string
		engine  pfmengine.ID
		capture string
		want    string
	}{
		{"opencode idle", pfmengine.OpenCode, openCodeIdlePane, StateIdle},
		{"opencode busy", pfmengine.OpenCode, openCodeBusyPane, StateWorking},
		{"claude idle", pfmengine.Claude, "conversation\n❯ \n", StateIdle},
		{"claude busy", pfmengine.Claude, "thinking\n· 4s · esc to interrupt\n", StateWorking},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := PaneState(test.engine, test.capture); got != test.want {
				t.Fatalf("PaneState(%s) = %q, want %q", test.engine, got, test.want)
			}
		})
	}
}
