package chatrouter

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// A stored schedule leaves pfm's table only once crosschat took it, one already set by a move that was
// cut off is not set again, and one crosschat refuses stays.
func TestStoredSchedulesMoveOnce(t *testing.T) {
	now := time.Now()
	ctx := context.Background()
	listed := func(rows ...map[string]any) FakeAnswer { return FakeAnswer{JSON: rows} }
	soon := now.Add(48 * time.Hour).Truncate(time.Second)
	every := fleetdb.Schedule{
		SessionID: "s-1", Engine: "claude", Prompt: "tick", Interval: time.Hour, Created: now,
	}
	once := fleetdb.Schedule{
		SessionID: "s-1", Engine: "claude", Prompt: "one", Interval: time.Hour, Once: true,
		NextFire: soon, Created: now,
	}
	overdue := every
	overdue.NextFire = now.Add(-time.Hour)
	every.NextFire = soon // a repeating row keeps its phase
	const list = `schedule {"args":["ls"],"json":true}`
	const address = `resolve {"args":["s-1"]}`
	phased := `schedule {"args":["set"],"at":"` + soon.Format(time.RFC3339) +
		`","chat":"s-1","every":"1h0m0s","json":true,"prompt":"tick","wake":true}`
	refusal := FakeAnswer{Exit: 1, Failed: true, Text: "crosschat: schedule: no"}
	for _, test := range []struct {
		name    string
		row     fleetdb.Schedule
		marker  string
		answers []FakeAnswer
		asked   []string
		left    int
		fails   bool
	}{
		{
			name: "repeating", row: every,
			answers: []FakeAnswer{listed(), resolvedAs("idle", ""), {}, listed()},
			asked:   []string{list, address, phased, list},
		},
		{
			name: "one time keeps its moment", row: once,
			answers: []FakeAnswer{listed(), resolvedAs("idle", ""), {}, listed()},
			asked: []string{
				list, address, `schedule {"args":["set"],"at":"` + soon.Format(time.RFC3339) + `","chat":"s-1","json":true,"prompt":"one","wake":true}`, list,
			},
		},
		{
			name: "overdue fires its missed turn at once", row: overdue,
			answers: []FakeAnswer{listed(), resolvedAs("idle", ""), {}, listed()},
			asked: []string{
				list, address, `schedule {"args":["set"],"chat":"s-1","every":"1h0m0s","in":"1s","json":true,"prompt":"tick","wake":true}`, list,
			},
		},
		{
			name: "cut off after the set", row: every, marker: `{"id":1,"before":[4]}`,
			answers: []FakeAnswer{listed(map[string]any{"schedule_id": 9, "body": "tick", "every": "1h", "to": "w1"}), resolvedAs("idle", ""), resolvedAs("idle", ""), listed()},
			asked:   []string{list, address, `resolve {"args":["w1"]}`, list},
		},
		{
			name: "cut off, the new schedule is another chat's", row: every, marker: `{"id":1,"before":[4]}`,
			answers: []FakeAnswer{
				listed(map[string]any{"schedule_id": 9, "body": "tick", "every": "1h", "to": "w2"}), resolvedAs("idle", ""),
				{JSON: map[string]any{"chat_id": "c-2", "session_id": "s-2"}},
				resolvedAs("idle", ""),
				{},
				listed(),
			},
			asked: []string{list, address, `resolve {"args":["w2"]}`, address, phased, list},
		},
		{
			name: "refused", row: every, left: 1, fails: true,
			answers: []FakeAnswer{listed(), resolvedAs("idle", ""), refusal, listed()},
			asked:   []string{list, address, phased, list},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime := acting(t)
			state := fleetdb.OpenSharedState(ctx, runtime.Paths)
			defer func() {
				if err := state.Close(); err != nil {
					t.Error(err)
				}
			}()
			id, err := state.CreateSchedule(ctx, test.row)
			if err != nil || id != 1 {
				t.Fatalf("create = %d, %v", id, err)
			}
			marker := filepath.Join(filepath.Dir(runtime.Paths.StateDB), "schedule-move.json")
			if test.marker != "" {
				if err := os.WriteFile(marker, []byte(test.marker), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			verbs, fake := over(t, runtime, test.answers...)
			var warnings strings.Builder
			verbs.Warnings = &warnings
			err = verbs.FireSchedules(ctx)
			rows, readErr := state.Schedules(ctx)
			if readErr != nil || len(rows) != test.left || (err != nil) != test.fails {
				t.Errorf("rows %+v (%v), err %v, warnings %q; want %d rows, fails %v",
					rows, readErr, err, warnings.String(), test.left, test.fails)
			}
			if test.fails && !strings.Contains(warnings.String(), "schedule pfm:1 (s-1) stays: schedule: no") {
				t.Errorf("warnings %q do not name the row", warnings.String())
			}
			if asked := asked(t, fake); !reflect.DeepEqual(asked, test.asked) {
				t.Errorf("asked %q, want %q", asked, test.asked)
			}
		})
	}
}

// A move pfm cancels leaves its rows for the next one and names none of them.
func TestACancelledMoveNamesNoSchedule(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runtime := acting(t)
	state := fleetdb.OpenSharedState(t.Context(), runtime.Paths)
	defer func() {
		if err := state.Close(); err != nil {
			t.Error(err)
		}
	}()
	for _, prompt := range []string{"tick", "tock"} {
		row := fleetdb.Schedule{
			SessionID: "s-1", Engine: "claude", Prompt: prompt, Interval: time.Hour, Created: time.Now(),
		}
		if _, err := state.CreateSchedule(t.Context(), row); err != nil {
			t.Fatal(err)
		}
	}
	verbs, fake := over(t, runtime)
	var warnings strings.Builder
	verbs.Warnings = &warnings
	held := make(chan struct{})
	defer close(held)
	fake.Answer = func(FakeCall) FakeAnswer {
		cancel()
		<-held // still at work when pfm leaves
		return FakeAnswer{}
	}
	err := verbs.FireSchedules(ctx)
	rows, readErr := state.Schedules(t.Context())
	if readErr != nil || len(rows) != 2 || warnings.String() != "" || err == nil {
		t.Fatalf("FireSchedules = %q, warnings %q, %d rows left (%v); want an error, no warning, 2 rows",
			errText(err), warnings.String(), len(rows), readErr)
	}
}
