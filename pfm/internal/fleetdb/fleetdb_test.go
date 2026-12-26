package fleetdb

import (
	"context"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestKillWithRevisionRollsBackOnlyAnInsertedRow(t *testing.T) {
	for name, existing := range map[string]bool{"insert": false, "concurrent prior kill": true} {
		t.Run(name, func(t *testing.T) {
			state := openTestStore(t)
			ctx := context.Background()
			if existing {
				must(t, state.Kill(ctx, "owner", 42))
			}
			revision, err := state.KillWithRevision(ctx, "owner", 42)
			must(t, err)
			if (revision != "") == existing {
				t.Fatalf("rollback revision %q, existing=%v; only inserts own rollback", revision, existing)
			}
			expect(t, "UnkillIfRevision()", !existing)(state.UnkillIfRevision(ctx, "owner", revision))
			records, err := state.KilledRecords(ctx)
			if _, present := records["owner"]; err != nil || present != existing {
				t.Fatalf("kill after rollback = %v, %v; want present=%v", records, err, existing)
			}
		})
	}
}

func TestOperatorKillLifecycle(t *testing.T) {
	t.Parallel()
	state := openTestStore(t)
	ctx := context.Background()
	record := func(label, id string, at int64, payload ...int64) {
		t.Helper()
		want := KilledRecord{KilledAt: at}
		if len(payload) == 1 {
			want.AtPayload = &payload[0]
		}
		records, err := state.KilledRecords(ctx)
		expect(t, label, want)(records[id], err)
	}

	must(t, state.Kill(ctx, "unkilled", 42))
	expect(t, "first Unkill()", true)(state.Unkill(ctx, "unkilled"))
	expect(t, "second Unkill()", false)(state.Unkill(ctx, "unkilled"))

	expect(t, "missing ReassertKill()", false)(state.ReassertKill(ctx, "reassert"))
	must(t, state.KillUntilPrompt(ctx, "reassert", 42, 3))
	expect(t, "standing ReassertKill()", true)(state.ReassertKill(ctx, "reassert"))
	record("reasserted kill keeps its time, permanent", "reassert", 42)

	// A clear kill's baseline only moves forward, and never weakens a permanent kill.
	must(t, state.KillUntilPrompt(ctx, "cleared", 10, 2))
	must(t, state.KillUntilPrompt(ctx, "cleared", 11, 3))
	record("repeated clear kill", "cleared", 11, 3)
	expect(t, "stale conditional unkill", false)(state.UnkillIfPayload(ctx, "cleared", 2))
	must(t, state.Kill(ctx, "cleared", 12))
	must(t, state.KillUntilPrompt(ctx, "cleared", 13, 4))
	record("clear over a permanent kill", "cleared", 12)
	must(t, state.KillUntilPrompt(ctx, "expiring", 20, 5))
	expect(t, "matching conditional unkill", true)(state.UnkillIfPayload(ctx, "expiring", 5))
}

// A store that could not open reports its reason from every write and read, never success or emptiness.
func TestDegradedStoreRefusesEveryOperation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := unusableStateDB(t)
	state := OpenSharedState(ctx, paths.Values{StateDB: path})
	t.Cleanup(func() { _ = state.Close() })
	if state.Degraded() == nil {
		t.Fatal("Degraded() = nil, want the reason the database is unusable")
	}
	reason := "inspect shared state database " + path + ": stat " + path + ": not a directory"
	events, commsErr := state.CommsSince(ctx, 0, 5)
	if events != nil {
		t.Errorf("degraded CommsSince() = %#v, want nil", events)
	}
	for name, test := range map[string]struct {
		err    error
		prefix string
	}{
		"RecordComms": {
			state.RecordComms(ctx, CommsEvent{Kind: KindCall, Message: "x"}), "record comms event: ",
		},
		"CommsSince": {commsErr, "query comms events: "},
		"RecordLaunch": {
			RecordLaunch(ctx, paths.Values{StateDB: path}, Launch{SessionID: "failure"}, 11), "record launch failure: ",
		},
	} {
		if got := errorText(test.err); got != test.prefix+reason {
			t.Errorf("degraded %s = %q, want %q", name, got, test.prefix+reason)
		}
	}
	_, killedErr := state.KilledAt(ctx)
	_, schedulesErr := state.Schedules(ctx)
	_, unseenErr := state.UnseenScheduleSessionIDs(ctx)
	_, firedErr := state.MarkScheduleFired(ctx, 1, scheduleBase)
	for name, err := range map[string]error{
		"Kill": state.Kill(ctx, "not-written", 7), "KilledAt": killedErr, "Schedules": schedulesErr,
		"UnseenScheduleSessionIDs": unseenErr, "MarkScheduleFired": firedErr,
	} {
		if err == nil || !strings.Contains(err.Error(), "not a directory") {
			t.Errorf("degraded %s error = %v, want the open failure", name, err)
		}
	}
}

// child-add / child-list, in the shapes chat.sh writes them: a bare socket for a
// detached teammate and "<socket>\t<pane>" for one sharing this chat's server.
func TestChildrenRoundTripInCCDBShShapes(t *testing.T) {
	t.Parallel()
	state := openTestStore(t)
	ctx := context.Background()
	must(t, state.AddChild(ctx, KindNew, "chat-1", "cc-new-worker", 10))
	must(t, state.AddChild(ctx, KindPane, "chat-1", "cc-1-1-1\t%3", 11))
	// Repeat registration remains one row.
	must(t, state.AddChild(ctx, KindNew, "chat-1", "cc-new-worker", 12))
	for _, test := range []struct{ kind, want string }{{KindNew, "cc-new-worker"}, {KindPane, "cc-1-1-1\t%3"}} {
		got, fromTable, err := state.Children(ctx, test.kind, "chat-1")
		if !fromTable {
			t.Fatalf("Children(%s) fromTable = false", test.kind)
		}
		expect(t, "Children("+test.kind+")", []string{test.want})(got, err)
	}
}

func TestBranchSeatMarkersRoundTripWithoutChangingTheSchema(t *testing.T) {
	t.Parallel()
	state := openTestStore(t)
	ctx := context.Background()
	const socket = "cc-1800000000-42-7"
	must(t, state.RecordBranchSeat(ctx, socket, "parent-id", 123))
	expect(t, "BranchSeats()", map[string]BranchSeat{
		socket: {Socket: socket, Parent: "parent-id", CreatedAt: 123},
	})(state.BranchSeats(ctx))
	must(t, state.ClearBranchSeat(ctx, socket))
	if seats, err := state.BranchSeats(ctx); err != nil || len(seats) != 0 {
		t.Fatalf("branch seats after clear = %#v, %v; want none", seats, err)
	}
}

// openTestStore opens the in-memory shared state (OpenSharedStateMemory), migrated as the file
// is: the store a test of the queries runs on.
func openTestStore(t *testing.T) *Store {
	t.Helper()
	state := OpenSharedStateMemory(context.Background())
	if err := state.Degraded(); err != nil {
		t.Fatalf("OpenSharedStateMemory() degraded: %v", err)
	}
	t.Cleanup(func() { _ = state.Close() })
	return state
}

func queryColumn(t *testing.T, state *Store, query string) []string {
	t.Helper()
	rows, err := state.db.Query(query)
	if err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	defer closeAndReport(t, rows)
	var values []string
	for rows.Next() {
		var value string
		must(t, rows.Scan(&value))
		values = append(values, value)
	}
	must(t, rows.Err())
	return values
}
