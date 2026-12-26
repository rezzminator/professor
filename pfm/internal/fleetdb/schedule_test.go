package fleetdb

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

var scheduleBase = time.Unix(1_800_000_000, 0)

func newTestSchedule(session string, created time.Time, interval time.Duration) Schedule {
	return Schedule{
		SessionID: session, Engine: "claude", Label: "worker", Prompt: "check the build",
		Interval: interval, Created: created, SetByID: "setter-id", SetByLabel: "setter",
	}
}

func addSchedule(t *testing.T, state *Store, schedule Schedule) int64 {
	t.Helper()
	id, err := state.CreateSchedule(context.Background(), schedule)
	must(t, err)
	return id
}

// wantIDs fails unless the call returned exactly these schedules, in order.
func wantIDs(t *testing.T, label string, ids ...int64) func([]Schedule, error) {
	t.Helper()
	return func(schedules []Schedule, err error) {
		t.Helper()
		got := []int64{}
		for index := range schedules {
			got = append(got, schedules[index].ID)
		}
		expect(t, label, append([]int64{}, ids...))(got, err)
	}
}

func TestScheduleLifecycle(t *testing.T) {
	t.Parallel()
	state := openTestStore(t)
	ctx := context.Background()
	base := time.Unix(1_800_000_000, 0) // scheduleBase predates testjail's change of time.Local
	weekly := addSchedule(t, state, newTestSchedule("s-1", base, 7*24*time.Hour))
	hourly := addSchedule(t, state, newTestSchedule("s-2", base, time.Hour))
	one := func(label string, id int64) Schedule {
		t.Helper()
		got, found, err := state.Schedule(ctx, id)
		if err != nil || !found {
			t.Fatalf("%s: Schedule(%d) = found %v, %v", label, id, found, err)
		}
		return got
	}
	wantIDs(t, "Schedules()", hourly, weekly)(state.Schedules(ctx))
	want := newTestSchedule("s-1", base, 7*24*time.Hour)
	want.ID = weekly
	want.NextFire = base.Add(7 * 24 * time.Hour)
	expect(t, "Schedule()", want)(one("created", weekly), nil)

	wantIDs(t, "DueSchedules(before)")(state.DueSchedules(ctx, base.Add(time.Hour-time.Nanosecond)))
	now := base.Add(3 * time.Hour)
	wantIDs(t, "DueSchedules(now)", hourly)(state.DueSchedules(ctx, now))

	expect(t, "RecordScheduleFailure()", true)(state.RecordScheduleFailure(ctx, hourly, now, "chat not found"))
	due, err := state.DueSchedules(ctx, now)
	if err != nil || len(due) != 1 || due[0].LastError != "chat not found" || !due[0].LastErrorAt.Equal(now) {
		t.Fatalf("failed schedule must stay due with its error: %+v, %v", due, err)
	}

	// Three intervals were missed; one fire reschedules from now, no burst.
	expect(t, "MarkScheduleFired()", true)(state.MarkScheduleFired(ctx, hourly, now))
	got := one("fired", hourly)
	if !got.Unseen || !got.LastFired.Equal(now) || !got.NextFire.Equal(now.Add(time.Hour)) ||
		got.LastError != "" || !got.LastErrorAt.IsZero() {
		t.Fatalf("fired schedule = %+v", got)
	}
	wantIDs(t, "DueSchedules(after fire)")(state.DueSchedules(ctx, now))

	expect(t, "UnseenScheduleSessionIDs()", map[string]bool{"s-2": true})(state.UnseenScheduleSessionIDs(ctx))
	expect(t, "ClearScheduleUnseen()", true)(state.ClearScheduleUnseen(ctx, "s-2"))
	if unseen, err := state.UnseenScheduleSessionIDs(ctx); err != nil || len(unseen) != 0 {
		t.Fatalf("UnseenScheduleSessionIDs() after clear = %v, %v", unseen, err)
	}

	expect(t, "RekeySchedules()", true)(state.RekeySchedules(ctx, "s-1", "s-1b"))
	expect(t, "rekeyed session", "s-1b")(one("rekeyed", weekly).SessionID, nil)
	expect(t, "RekeySchedules(absent)", false)(state.RekeySchedules(ctx, "absent", "other"))

	expect(t, "RemoveSchedule()", true)(state.RemoveSchedule(ctx, weekly))
	expect(t, "RemoveSchedule(again)", false)(state.RemoveSchedule(ctx, weekly))
	if _, found, err := state.Schedule(ctx, weekly); err != nil || found {
		t.Fatalf("Schedule(removed) found=%v err=%v", found, err)
	}
}

func TestCreateScheduleRefusesInvalidInput(t *testing.T) {
	t.Parallel()
	state := openTestStore(t)
	for name, mutate := range map[string]func(*Schedule){
		"below minimum": func(r *Schedule) { r.Interval = MinScheduleInterval - time.Second },
		"empty prompt":  func(r *Schedule) { r.Prompt = "  " },
		"empty session": func(r *Schedule) { r.SessionID = "" },
		"empty engine":  func(r *Schedule) { r.Engine = "" },
		"zero created":  func(r *Schedule) { r.Created = time.Time{} },
	} {
		schedule := newTestSchedule("s-1", scheduleBase, time.Hour)
		mutate(&schedule)
		if _, err := state.CreateSchedule(context.Background(), schedule); !errors.Is(err, ErrInvalidSchedule) {
			t.Errorf("%s: CreateSchedule() error = %v, want ErrInvalidSchedule", name, err)
		}
	}
	addSchedule(t, state, newTestSchedule("s-1", scheduleBase, MinScheduleInterval))
}

func TestScheduleProblemsNamesFailedAndOverdue(t *testing.T) {
	t.Parallel()
	state := openTestStore(t)
	ctx := context.Background()
	failed := addSchedule(t, state, newTestSchedule("failed", scheduleBase, 24*time.Hour))
	overdue := addSchedule(t, state, newTestSchedule("overdue", scheduleBase, time.Hour))
	addSchedule(t, state, newTestSchedule("healthy", scheduleBase, 7*24*time.Hour))
	now := scheduleBase.Add(3 * time.Hour)
	_, err := state.RecordScheduleFailure(ctx, failed, now, "resume refused")
	must(t, err)
	wantIDs(t, "ScheduleProblems()", overdue, failed)(state.ScheduleProblems(ctx, now, time.Hour))
}

// TestSharedOpenBringsAnOlderSchedulesTable: a version-3 file an older pfm left keeps
// its reminders rows under the schedules name and indexes, and a schedules table
// without the once column gains it, its rows recurring.
func TestSharedOpenBringsAnOlderSchedulesTable(t *testing.T) {
	const row = `(session_id,engine,prompt,interval_ns,next_fire_ns,created_ns)
VALUES('kept','claude','check the build',3600000000000,5,1);`
	processClock(t)
	for name, seed := range map[string]string{
		"reminders is renamed": v3Schema + "INSERT INTO reminders" + row,
		"once is added":        v3Schema + hiddenRevisionDDL + ";" + schedulesRenameDDL + ";INSERT INTO schedules" + row,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "pfm.db")
			seedSharedState(t, path, seed)
			state := openState(t, path)
			all, err := state.Schedules(context.Background())
			if err != nil || len(all) != 1 || all[0].SessionID != "kept" || all[0].Prompt != "check the build" ||
				all[0].Once {
				t.Fatalf("Schedules() = %+v, %v; want the kept recurring row", all, err)
			}
			wantScalar(t, state.db, "PRAGMA user_version", SchemaVersion)
			got := queryColumn(t, state,
				"SELECT name FROM sqlite_master WHERE name LIKE 'reminders%' OR name LIKE 'schedules%' ORDER BY name")
			expect(t, "schema objects", []string{"schedules", "schedules_next_fire", "schedules_session"})(got, nil)
		})
	}
}

// TestOneTimeScheduleFiresOnceThenLeavesWhenSeen: a one-time schedule is due at
// its fire time, never again once fired — neither due nor an overdue problem —
// keeps its unseen pin until its chat is opened, and is then gone; a recurring
// schedule of the same chat stays.
func TestOneTimeScheduleFiresOnceThenLeavesWhenSeen(t *testing.T) {
	t.Parallel()
	state := openTestStore(t)
	ctx := context.Background()
	fireAt := scheduleBase.Add(2 * time.Hour)
	once := addSchedule(t, state, Schedule{
		SessionID: "s-1", Engine: "claude", Prompt: "check once", Interval: 2 * time.Hour,
		Once: true, NextFire: fireAt, Created: scheduleBase,
	})
	recurring := addSchedule(t, state, newTestSchedule("s-1", scheduleBase, time.Hour))
	due, err := state.DueSchedules(ctx, fireAt)
	wantIDs(t, "DueSchedules(fire time)", recurring, once)(due, err)
	if !due[1].Once {
		t.Fatalf("one-time schedule = %+v, want Once", due[1])
	}
	_, err = state.MarkScheduleFired(ctx, once, fireAt)
	must(t, err)
	later := fireAt.Add(48 * time.Hour)
	wantIDs(t, "DueSchedules(after its fire)", recurring)(state.DueSchedules(ctx, later))
	wantIDs(t, "ScheduleProblems(after its fire)", recurring)(state.ScheduleProblems(ctx, later, 15*time.Minute))
	fired, found, err := state.Schedule(ctx, once)
	if err != nil || !found || !fired.Unseen || !fired.NextFire.Equal(fireAt) || !fired.LastFired.Equal(fireAt) {
		t.Fatalf("fired one-time schedule = %+v, found %v, %v; want unseen, fired at %v", fired, found, err, fireAt)
	}
	expect(t, "ClearScheduleUnseen()", true)(state.ClearScheduleUnseen(ctx, "s-1"))
	wantIDs(t, "Schedules() after the chat was seen", recurring)(state.Schedules(ctx))
}
