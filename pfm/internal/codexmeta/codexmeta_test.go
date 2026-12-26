package codexmeta

import (
	"testing"
	"time"
)

func TestRolloutNames(t *testing.T) {
	plusTwo := time.FixedZone("UTC+2", 2*60*60)
	stamp := time.Date(2026, 9, 20, 6, 30, 5, 0, time.UTC)
	for _, tc := range []struct {
		name, id, rolloutID string
		started             time.Time
		stamped, ok         bool
	}{
		{"rollout-2026-09-20T08-30-05-019a-thread.jsonl", "019a-thread", "019a-thread", stamp, true, true},
		{"rollout-2026-09-20T08-30-05-019a-thread.jsonl.zst", "019a-thread", "019a-thread", stamp, true, true},
		{"rollout-2026-09-20T08-30-05-019a-thread.zst", "", "2026-09-20T08-30-05-019a-thread.zst", time.Time{}, false, false},
		{"rollout-2026-13-20T08-30-05-x.jsonl", "x", "x", time.Time{}, false, true},
		{"rollout-2026-09-20T08-30-05-.jsonl", "", "2026-09-20T08-30-05-", time.Time{}, false, false},
		{"rollout-unusual.jsonl", "", "unusual", time.Time{}, false, false},
		{"rollout-unusual.jsonl.zst", "", "unusual", time.Time{}, false, false},
	} {
		id, started, stamped, ok := ParseRolloutName(tc.name, plusTwo)
		if id != tc.id || ok != tc.ok || stamped != tc.stamped || (stamped && !started.Equal(tc.started)) {
			t.Errorf("ParseRolloutName(%q) = %q %v %v %v; want %q %v %v %v",
				tc.name, id, started, stamped, ok, tc.id, tc.started, tc.stamped, tc.ok)
		}
		if got := RolloutID(tc.name); got != tc.rolloutID {
			t.Errorf("RolloutID(%q) = %q, want %q", tc.name, got, tc.rolloutID)
		}
	}
}
