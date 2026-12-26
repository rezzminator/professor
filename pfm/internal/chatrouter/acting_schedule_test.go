package chatrouter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// ls marks a fire since the chat was last opened, and only that one.
func TestScheduleListMarksUnseenFires(t *testing.T) {
	ctx := context.Background()
	opened := time.Date(2026, 10, 11, 12, 0, 0, 0, time.Local)
	for _, test := range []struct {
		name, last, want string
		open             bool
	}{
		{name: "never fired", last: "-", want: "-", open: true},
		{name: "fired before the opening", last: "2026-10-11 11:59:59", want: "-", open: true},
		{name: "fired in the opening's second", last: "2026-10-11 12:00:00", want: "-", open: true},
		{name: "fired after it", last: "2026-10-11 12:00:01", want: "yes", open: true},
		{name: "never opened", last: "2026-10-11 11:00:00", want: "yes"},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime := acting(t)
			state := fleetdb.OpenSharedState(ctx, runtime.Paths)
			defer func() {
				if err := state.Close(); err != nil {
					t.Error(err)
				}
			}()
			if test.open {
				value := strconv.FormatInt(opened.UnixNano(), 10)
				if err := state.SetMeta(ctx, chat.OpenedKey+"s-1", value, 1); err != nil {
					t.Fatal(err)
				}
			}
			answers := []FakeAnswer{{JSON: []map[string]any{{"schedule_id": 1, "to": "w1", "last_at": test.last}}}}
			if test.last != "-" {
				answers = append(answers, resolvedAs("idle", ""))
			}
			verbs, _ := over(t, runtime, answers...)
			rows, _, err := verbs.ScheduleList(ctx)
			if err != nil || len(rows) != 1 || rows[0].Unseen != test.want {
				t.Fatalf("rows %+v, %v; want unseen %q", rows, err, test.want)
			}
		})
	}
}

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

// A row is looked up by the chat id it carries. A chat crosschat can no longer name is "?" with no
// warning; a lookup that failed is warned.
func TestScheduleListUnseenLookup(t *testing.T) {
	const fired = "2026-10-11 11:00:00"
	for _, test := range []struct {
		name, toChat, asked, warned string
		answers                     []FakeAnswer
	}{
		{
			name: "by its chat id", toChat: "c0ffee00-1111", asked: "c0ffee00-1111",
			answers: []FakeAnswer{resolvedAs("ended", "")},
		},
		{
			name: "a name no chat answers to", asked: "w1",
			answers: []FakeAnswer{{Exit: 4, Text: `crosschat: no chat matches "w1"`, Failed: true}},
		},
		{
			name: "a name several chats answer to", asked: "w1",
			answers: []FakeAnswer{{Exit: 2, Text: `crosschat: "w1" matches 2 chats: a, b`, Failed: true}},
		},
		{
			name: "a store that failed", asked: "w1",
			answers: []FakeAnswer{{Exit: 1, Text: "crosschat: database is locked", Failed: true}},
			warned:  "pfm chat schedule ls: unseen of w1: database is locked\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			row := map[string]any{"schedule_id": 1, "to": "w1", "last_at": fired}
			if test.toChat != "" {
				row["to_chat"] = test.toChat
			}
			answers := append([]FakeAnswer{{JSON: []map[string]any{row}}}, test.answers...)
			verbs, fake := over(t, acting(t), answers...)
			var warnings bytes.Buffer
			verbs.Warnings = &warnings
			rows, _, err := verbs.ScheduleList(t.Context())
			if err != nil || len(rows) != 1 {
				t.Fatalf("rows %+v, %v; want one row", rows, err)
			}
			want := "?"
			if test.toChat != "" {
				want = "yes"
			}
			if rows[0].Unseen != want || warnings.String() != test.warned {
				t.Errorf("unseen %q, warned %q; want %q and %q", rows[0].Unseen, warnings.String(), want, test.warned)
			}
			calls := asked(t, fake)
			if len(calls) != 2 || !strings.Contains(calls[1], `"`+test.asked+`"`) {
				t.Errorf("calls %q; want the chat looked up as %q", calls, test.asked)
			}
		})
	}
}
