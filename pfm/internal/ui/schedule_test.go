package ui

import (
	"errors"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/rezzminator/professor/pfm/internal/compose"
)

// TestScheduleFiredRowsSortAboveEveryPinAndGroup pins the schedule order: a row
// with an unseen fired schedule precedes the pinned update and new-chat rows
// and every project and name group, and leaves its name group.
func TestScheduleFiredRowsSortAboveEveryPinAndGroup(t *testing.T) {
	tests := []struct {
		name           string
		fired          []string
		wantFirst      []string
		wantGroupCount int
		wantGrouped    []string
	}{
		{
			name:           "group member and later-project row",
			fired:          []string{"grp:b", "late"},
			wantFirst:      []string{"grp:b", "late", "update", "new"},
			wantGroupCount: 2,
			wantGrouped:    []string{"grp:a", "grp:c"},
		},
		{
			name:           "later-project row only",
			fired:          []string{"late"},
			wantFirst:      []string{"late", "update", "new"},
			wantGroupCount: 3,
			wantGrouped:    []string{"grp:a", "grp:b", "grp:c"},
		},
		{
			name:           "every group member fired empties the group",
			fired:          []string{"grp:a", "grp:b", "grp:c"},
			wantFirst:      []string{"grp:a", "grp:b", "grp:c", "update", "new"},
			wantGroupCount: 0,
			wantGrouped:    nil,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			snapshot := fixtureSnapshot(120)
			snapshot.MergeNewChat = true
			snapshot.Rows = []compose.Row{
				{Kind: compose.ProfessorUpdate, ID: "update", Name: "update", Project: "alpha", ActivityNS: 1},
				{Kind: compose.NewClaude, ID: "new", Name: "new", Project: "alpha", ActivityNS: 2},
				{Kind: compose.LiveClaude, ID: "grp:a", Name: "grp:a", Project: "alpha", ActivityNS: 100},
				{Kind: compose.LiveClaude, ID: "grp:b", Name: "grp:b", Project: "alpha", ActivityNS: 90},
				{Kind: compose.LiveClaude, ID: "grp:c", Name: "grp:c", Project: "alpha", ActivityNS: 80},
				{Kind: compose.LiveClaude, ID: "late", Name: "late", Project: "omega", ActivityNS: 70},
			}
			for index := range snapshot.Rows {
				snapshot.Rows[index].ScheduleFired = slices.Contains(test.fired, snapshot.Rows[index].ID)
			}
			model := NewModel(snapshot)
			if len(model.filtered) < len(test.wantFirst) {
				t.Fatalf("filtered = %v, want at least %d rows", model.filtered, len(test.wantFirst))
			}
			for position, wantID := range test.wantFirst {
				if got := model.rows[model.filtered[position]].ID; got != wantID {
					t.Fatalf("filtered[%d] = %q, want %q (order %v)", position, got, wantID, model.filtered)
				}
			}
			var grouped []string
			for index, group := range model.nameGroups {
				if group.count != test.wantGroupCount {
					t.Fatalf("group %q count = %d, want %d", group.name, group.count, test.wantGroupCount)
				}
				grouped = append(grouped, model.rows[index].ID)
			}
			slices.Sort(grouped)
			if !slices.Equal(grouped, test.wantGrouped) {
				t.Fatalf("grouped rows = %v, want %v", grouped, test.wantGrouped)
			}
		})
	}
}

// TestDismissClearsAFiredScheduleWithoutOpeningTheChat drives Enter on the
// dismiss action: a fired row is cleared through the applier once and unpinned;
// an unfired row is refused; an applier error leaves the row fired.
func TestDismissClearsAFiredScheduleWithoutOpeningTheChat(t *testing.T) {
	fired := compose.Row{Kind: compose.ResumeClaude, ID: "fired-1", Name: "Fired", Project: "p", ScheduleFired: true}
	calm := compose.Row{Kind: compose.ResumeClaude, ID: "calm-1", Name: "Calm", Project: "p"}
	cases := []struct {
		name        string
		cursorID    string
		applier     func(*[]compose.Row) func(compose.Row) error
		wantStatus  string
		wantFired   bool
		wantApplied int
	}{
		{"fired row", fired.ID, func(got *[]compose.Row) func(compose.Row) error {
			return func(row compose.Row) error { *got = append(*got, row); return nil }
		}, "dismissed — Fired", false, 1},
		{"unfired row", calm.ID, func(got *[]compose.Row) func(compose.Row) error {
			return func(row compose.Row) error { *got = append(*got, row); return nil }
		}, "dismiss refused — Calm has no fired schedule", true, 0},
		{"applier error", fired.ID, func(*[]compose.Row) func(compose.Row) error {
			return func(compose.Row) error { return errors.New("db locked") }
		}, "dismiss failed — Fired: db locked", true, 0},
		{
			"no applier", fired.ID, func(*[]compose.Row) func(compose.Row) error { return nil },
			"dismiss refused — this picker cannot clear schedules", true, 0,
		},
	}
	for _, test := range cases {
		var applied []compose.Row
		model := NewModel(Snapshot{
			Rows: []compose.Row{calm, fired}, InitialCursorID: test.cursorID,
			ApplyDismiss: test.applier(&applied),
		})
		model.actionIndex = 4
		model, cmd := applyKey(t, model, specialKey(tea.KeyEnter))
		if cmd != nil || model.outcome == OutcomeSelected {
			t.Errorf("%s: dismiss must not open the chat: cmd=%v outcome=%v", test.name, cmd != nil, model.outcome)
		}
		if model.killStatus != test.wantStatus {
			t.Errorf("%s: status = %q, want %q", test.name, model.killStatus, test.wantStatus)
		}
		if len(applied) != test.wantApplied || (test.wantApplied == 1 && applied[0].ID != fired.ID) {
			t.Errorf("%s: applier calls = %+v, want %d for %q", test.name, applied, test.wantApplied, fired.ID)
		}
		got := model.rows[slices.IndexFunc(model.rows, func(row compose.Row) bool { return row.ID == fired.ID })].ScheduleFired
		if got != test.wantFired {
			t.Errorf("%s: fired row ScheduleFired = %v, want %v", test.name, got, test.wantFired)
		}
		if selected, ok := model.selectedRow(); !ok || selected.ID != test.cursorID {
			t.Errorf("%s: cursor on %q (ok=%v), want it kept on %q", test.name, selected.ID, ok, test.cursorID)
		}
	}
}

// TestDismissedRowStaysClearAcrossAStaleRefresh pins the hold: a refresh whose
// flags were read before the clear (a facts reread, a pass in flight) does not
// re-mark the dismissed row nor write into the refresh's shared rows; one read
// after the clear is trusted, a schedule that fired again included.
func TestDismissedRowStaysClearAcrossAStaleRefresh(t *testing.T) {
	fired := compose.Row{Kind: compose.ResumeClaude, ID: "fired-1", Name: "Fired", Project: "p", ScheduleFired: true}
	clean := fired
	clean.ScheduleFired = false
	before := time.Now().UnixNano()
	cases := []struct {
		name  string
		after compose.Row
		want  bool
	}{
		{"read clean after the clear", clean, false},
		{"fired again before any clean read", fired, true},
	}
	for _, test := range cases {
		model := NewModel(Snapshot{Rows: []compose.Row{fired}, ApplyDismiss: func(compose.Row) error { return nil }})
		model.dismiss(fired)
		stale := []compose.Row{fired}
		model.applyRefresh(Snapshot{Rows: stale, SchedulesReadNS: before})
		if model.rows[0].ScheduleFired || !stale[0].ScheduleFired {
			t.Fatalf("%s: stale refresh: row fired = %v, refresh rows fired = %v, want false and true (untouched)",
				test.name, model.rows[0].ScheduleFired, stale[0].ScheduleFired)
		}
		fresh := time.Now().Add(time.Second).UnixNano()
		model.applyRefresh(Snapshot{Rows: []compose.Row{test.after}, SchedulesReadNS: fresh})
		if got := model.rows[0].ScheduleFired; got != test.want {
			t.Fatalf("%s: fresh read: row fired = %v, want %v", test.name, got, test.want)
		}
		later := time.Now().Add(2 * time.Second).UnixNano()
		model.applyRefresh(Snapshot{Rows: []compose.Row{fired}, SchedulesReadNS: later})
		if !model.rows[0].ScheduleFired {
			t.Fatalf("%s: a later fire must mark the row again", test.name)
		}
	}
}
