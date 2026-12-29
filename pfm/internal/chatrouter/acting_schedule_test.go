package chatrouter

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// A one-time schedule that fired stays listed, in the rows and in the JSON, until its chat is opened.
func TestScheduleListKeepsAOneTimeFireUntilSeen(t *testing.T) {
	const fired = "2026-10-11 11:00:00"
	for _, seen := range []bool{false, true} {
		runtime := acting(t)
		if seen {
			state := fleetdb.OpenSharedState(t.Context(), runtime.Paths)
			opened := time.Date(2026, 10, 11, 12, 0, 0, 0, time.Local)
			err := state.SetMeta(t.Context(), chat.OpenedKey+"s-1", strconv.FormatInt(opened.UnixNano(), 10), 1)
			if err := errors.Join(err, state.Close()); err != nil {
				t.Fatal(err)
			}
		}
		verbs, _ := over(t, runtime, FakeAnswer{JSON: []map[string]any{
			{"schedule_id": 1, "to": "w1", "next": "-", "last_at": fired},
			{"schedule_id": 2, "to": "w1", "next": "2030-01-02 03:04:05"},
		}}, resolvedAs("idle", ""))
		rows, answer, err := verbs.ScheduleList(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		want := []int64{1, 2}
		if seen {
			want = want[1:]
		}
		var printed []ScheduleRow
		if err := json.Unmarshal(answer.JSON, &printed); err != nil {
			t.Fatal(err)
		}
		for _, got := range [][]ScheduleRow{rows, printed} {
			var ids []int64
			for _, row := range got {
				ids = append(ids, row.ID)
			}
			if !slices.Equal(ids, want) {
				t.Errorf("seen %t: schedules %v, want %v", seen, ids, want)
			}
		}
	}
}

// Removing a row still in pfm's table asks crosschat nothing: the move to crosschat would take the row
// first, and it would go on firing there.
func TestScheduleRemoveStoredRowStaysInPfm(t *testing.T) {
	runtime := acting(t)
	state := fleetdb.OpenSharedState(t.Context(), runtime.Paths)
	defer func() {
		if err := state.Close(); err != nil {
			t.Error(err)
		}
	}()
	id, err := state.CreateSchedule(t.Context(), fleetdb.Schedule{
		SessionID: "s-1", Engine: "cc", Prompt: "tick", Interval: time.Hour, Created: time.Unix(1, 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	verbs, _ := over(t, runtime) // no answer is written: any question to crosschat fails the test
	if err := verbs.ScheduleRemove(t.Context(), id, true); err != nil {
		t.Fatalf("ScheduleRemove = %v", err)
	}
	rows, err := state.Schedules(t.Context())
	if err != nil || len(rows) != 0 {
		t.Fatalf("schedules left = %+v, %v; want none", rows, err)
	}
}
