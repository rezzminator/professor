package chat

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/compose"
)

// TestRowStateNamesEveryLivenessWord pins a listed row's liveness word, what caller matching reads. A kill that
// closed nothing still wrote its tombstone: such a row says killed-but-live, never one of its two halves.
func TestRowStateNamesEveryLivenessWord(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		row  compose.Row
		want string
	}{
		{"live claude", compose.Row{Kind: compose.LiveClaude}, "idle"},
		{"live codex", compose.Row{Kind: compose.LiveCodex}, "idle"},
		{"live opencode", compose.Row{Kind: compose.LiveOpenCode}, "idle"},
		{"booting", compose.Row{Kind: compose.Booting}, "booting"},
		{"resumable", compose.Row{Kind: compose.ResumeClaude}, "resumable"},
		{"killed resumable", compose.Row{Kind: compose.ResumeClaude, Killed: true}, "resumable"},
		{"killed live claude", compose.Row{Kind: compose.LiveClaude, Killed: true}, "killed-but-live"},
		{"killed live codex", compose.Row{Kind: compose.LiveCodex, Killed: true}, "killed-but-live"},
		{"killed live opencode", compose.Row{Kind: compose.LiveOpenCode, Killed: true}, "killed-but-live"},
		{"killed live split", compose.Row{Kind: compose.LiveSplit, Killed: true}, "killed-but-live"},
		{"killed agent", compose.Row{Kind: compose.Agent, Killed: true}, "killed-but-live"},
		{"killed booting", compose.Row{Kind: compose.Booting, Killed: true}, "killed-but-live"},
		{"backend error", compose.Row{Kind: compose.LiveClaude, BackendError: "herdr down"}, "error"},
		{"lost herdr seat", compose.Row{Kind: compose.ResumeClaude, Backend: "herdr", LostNote: "gone"}, "lost"},
		{"herdr note on a live seat", compose.Row{Kind: compose.LiveClaude, Backend: "herdr", LostNote: "x"}, "idle"},
	}
	for _, testCase := range cases {
		if state := RowState(testCase.row); state != testCase.want {
			t.Errorf("%s: RowState = %q, want %q", testCase.name, state, testCase.want)
		}
	}
}
