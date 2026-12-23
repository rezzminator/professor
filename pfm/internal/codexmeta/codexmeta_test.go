package codexmeta

import (
	"testing"
	"time"
)

func TestParseRolloutName(t *testing.T) {
	plusTwo := time.FixedZone("UTC+2", 2*60*60)
	for _, tc := range []struct {
		name, id    string
		started     time.Time
		stamped, ok bool
	}{
		{"rollout-2026-09-20T08-30-05-019a-thread.jsonl", "019a-thread", time.Date(2026, 9, 20, 6, 30, 5, 0, time.UTC), true, true},
		{"rollout-2026-09-20T08-30-05-019a-thread.jsonl.zst", "019a-thread", time.Date(2026, 9, 20, 6, 30, 5, 0, time.UTC), true, true},
		{"rollout-2026-09-20T08-30-05-019a-thread.zst", "", time.Time{}, false, false},
		{"rollout-2026-13-20T08-30-05-x.jsonl", "x", time.Time{}, false, true},
		{"rollout-unusual.jsonl", "", time.Time{}, false, false},
		{"rollout-2026-09-20T08-30-05-.jsonl", "", time.Time{}, false, false},
	} {
		id, started, stamped, ok := ParseRolloutName(tc.name, plusTwo)
		if id != tc.id || ok != tc.ok || stamped != tc.stamped || (stamped && !started.Equal(tc.started)) {
			t.Fatalf("ParseRolloutName(%q) = %q %v %v %v; want %q %v %v %v",
				tc.name, id, started, stamped, ok, tc.id, tc.started, tc.stamped, tc.ok)
		}
	}
}

func TestRolloutID(t *testing.T) {
	for name, want := range map[string]string{
		"rollout-2026-01-02T03-04-05-id.jsonl":     "id",
		"rollout-2026-01-02T03-04-05-id.jsonl.zst": "id",
		"rollout-unusual.jsonl":                    "unusual",
		"rollout-unusual.jsonl.zst":                "unusual",
		"rollout-odd.zst":                          "odd.zst",
	} {
		if got := RolloutID(name); got != want {
			t.Fatalf("RolloutID(%q) = %q, want %q", name, got, want)
		}
	}
}
