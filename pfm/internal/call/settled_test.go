package call

import (
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// idleAfterAgentRecord is an idle Claude pane whose busy window still holds the
// transcript record a finished background agent leaves behind. Its "· 46s"
// matches busyPattern's `· \d+s` arm, and the "Read 27,615 tokens" record
// matches `\d+ tokens`; both are history, not a live turn.
const idleAfterAgentRecord = "● Agent \"Commit release fixes\" finished · 46s\n" +
	"⏺ Read 27,615 tokens from the notes\n" +
	"  Compaction is queued with its steer to follow.\n" +
	"─────────────────────────\n❯ \n─────────────────────────\n" +
	"  🟢 ▱▱▱▱ 8% │ .professor │ develop\n"

// TestIsFooterBusyIgnoresTranscriptRecords is the 2026-09-25 compaction that
// typed its /compact minutes late: a record line inside the busy window made
// the idle pane read busy, so the waiter missed the turn boundary. A record
// line is transcript; only the live spinner and footer say a turn is running.
func TestIsFooterBusyIgnoresTranscriptRecords(t *testing.T) {
	cases := []struct {
		name    string
		capture string
		want    bool
	}{
		{"idle pane under an agent-finished record", idleAfterAgentRecord, false},
		{"idle pane under a tokens record", "⏺ Read 27,615 tokens\n❯ \n", false},
		{"live spinner with seconds and tokens", idleAfterAgentRecord + "✻ Working… (12s · ↓ 100 tokens)\n", true},
		{"live spawning line", "● Agent \"X\" finished · 46s\n  Spawning … · 51s\n❯ \n", true},
		{"esc to interrupt footer", "● done · 3s\n  esc to interrupt\n", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsFooterBusy(pfmengine.Claude, tc.capture); got != tc.want {
				t.Fatalf("IsFooterBusy(%q) = %t, want %t", tc.capture, got, tc.want)
			}
		})
	}
}
