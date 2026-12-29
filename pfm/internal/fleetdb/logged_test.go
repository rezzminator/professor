package fleetdb

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// TestStoreOperationsRecordUnderTheDBComponent: every public fleetdb
// operation reaches SQLite through the store's logged statement helpers —
// one comp=db record per statement with the verb, table and rows — and a
// bound value (the chat id) never reaches the file.
// It stays serial: obs.Test swaps the process logger, so it never overlaps
// the package's parallel tests.
func TestStoreOperationsRecordUnderTheDBComponent(t *testing.T) {
	ctx, recorder := obs.Test(t)
	state := openTestStore(t)
	const id = "cccccccc-cccc-4ccc-8ccc-PLANTEDBOUND"
	must(t, state.Kill(ctx, id, 1700000000))
	_, err := state.KilledAt(ctx)
	must(t, err)
	_, _, err = state.Meta(ctx, "schema_version")
	must(t, err)
	statements := map[string]obs.Record{}
	for _, record := range recorder.Records() {
		if record.Message != "db.statement" {
			continue
		}
		comp, _ := record.Field(obs.FieldComp)
		kind, _ := record.Field("kind")
		if comp != "db" || kind != "fleet" {
			t.Fatalf("comp, kind = %v, %v; want db, fleet", comp, kind)
		}
		op, _ := record.Field("op")
		table, _ := record.Field("table")
		statements[fmt.Sprint(op, " ", table)] = record
	}
	for _, want := range []string{"insert hidden", "select hidden", "select meta"} {
		if _, found := statements[want]; !found {
			t.Fatalf("no %q statement record: %s", want, recorder.Raw())
		}
	}
	kill := statements["insert hidden"]
	if rows, _ := kill.Field("rows"); rows != float64(1) {
		t.Fatalf("kill rows = %v, want 1", rows)
	}
	if _, found := kill.Field(obs.FieldDur); !found {
		t.Fatalf("no dur_ms: %v", kill.Fields)
	}
	if strings.Contains(recorder.Raw(), "PLANTEDBOUND") || strings.Contains(recorder.Raw(), "INSERT") {
		t.Fatalf("a bound value or SQL text reached the file: %s", recorder.Raw())
	}
}

// TestListReadsSkipOnlyTheBadRow: a stored row a list read cannot decode costs
// that row alone — every other row is returned and one fleet.row.skipped
// warning names the table and the decode error. Serial: obs.Test swaps the
// process logger.
func TestListReadsSkipOnlyTheBadRow(t *testing.T) {
	const goodClear = "22222222-2222-4222-8222-222222222222"
	// listed reads a list and projects each row to its name.
	listed := func(err error, names ...string) (any, error) { return append([]string{}, names...), err }
	for _, test := range []struct {
		name    string
		seed    func(context.Context, *testing.T, *Store)
		read    func(context.Context, *Store) (any, error)
		want    any
		table   string
		skipped string
	}{
		{
			name: "seats",
			seed: func(_ context.Context, t *testing.T, state *Store) {
				run(t, state, `INSERT INTO seat(seat_id,session_id,engine,backend,tmux_socket,tmux_pane,herdr_socket,herdr_pane,herdr_workspace,
name,state,lost_note,updated_at,herdr_terminal_id,seat_host_pid,seat_host_start,seat_host_birth,end_pending) VALUES
('good','S1','claude','tmux','cc-1','%1','','','','alpha','live','',1,'',0,0,0,0),
('nameless','S2','claude','tmux','cc-2','%2','','','',NULL,'live','',2,'',0,0,0,0)`)
			},
			read: func(ctx context.Context, state *Store) (any, error) {
				seats, err := state.Seats(ctx)
				ids := []string{}
				for _, seat := range seats {
					ids = append(ids, seat.SeatID+"/"+seat.Name)
				}
				return listed(err, ids...)
			},
			want:    []string{"good/alpha"},
			table:   "seat",
			skipped: `read seat row: sql: Scan error on column index 9, name "name": converting NULL to string is unsupported`,
		},
		{
			name: "schedules",
			seed: func(_ context.Context, t *testing.T, state *Store) {
				addSchedule(t, state, newTestSchedule("s-good", scheduleBase, time.Hour))
				run(t, state, `INSERT INTO schedules(session_id,engine,prompt,interval_ns,next_fire_ns,created_ns)
VALUES('s-bad','claude','wake',3600000000000,1,'yesterday')`)
			},
			read: func(ctx context.Context, state *Store) (any, error) {
				schedules, err := state.Schedules(ctx)
				ids := []string{}
				for _, schedule := range schedules {
					ids = append(ids, schedule.SessionID)
				}
				// The lookup by id refuses the row the list skipped.
				_, found, lookupErr := state.Schedule(ctx, 2)
				ids = append(ids, fmt.Sprintf("lookup found=%v: %v", found, lookupErr))
				return ids, err
			},
			want: []string{"s-good", `lookup found=false: read schedule 2: scan: sql: Scan error on column index 7, ` +
				`name "created_ns": converting driver.Value type string ("yesterday") to a int64: invalid syntax`},
			table: "schedules",
			skipped: `list schedules: scan: sql: Scan error on column index 7, name "created_ns": ` +
				`converting driver.Value type string ("yesterday") to a int64: invalid syntax`,
		},
		{
			name: "comms",
			seed: func(ctx context.Context, t *testing.T, state *Store) {
				must(t, state.RecordComms(ctx, CommsEvent{AtNS: 10, Kind: KindCall, Target: "beta", Message: "kept"}))
				run(t, state, `INSERT INTO comms(at_ns,kind,message) VALUES('later','call','unreadable')`)
			},
			read: func(ctx context.Context, state *Store) (any, error) {
				events, err := state.CommsSince(ctx, 0, 10)
				messages := []string{}
				for _, event := range events {
					messages = append(messages, event.Message)
				}
				return listed(err, messages...)
			},
			want:  []string{"kept"},
			table: "comms",
			skipped: `sql: Scan error on column index 1, name "at_ns": ` +
				`converting driver.Value type string ("later") to a int64: invalid syntax`,
		},
		{
			// A kill whose id still reads stays killed with its time unknown;
			// only a row with no id at all is skipped.
			name: "kills",
			seed: func(ctx context.Context, t *testing.T, state *Store) {
				must(t, state.Kill(ctx, "good", 1700))
				run(t, state, `INSERT INTO hidden(uuid,hidden_at,at_payload) VALUES('timeless','noon',5)`)
			},
			read: func(ctx context.Context, state *Store) (any, error) {
				return state.KilledRecords(ctx)
			},
			want:  map[string]KilledRecord{"good": {KilledAt: 1700}, "timeless": {}},
			table: "hidden",
			skipped: `scan shared kill: sql: Scan error on column index 1, name "hidden_at": ` +
				`converting driver.Value type string ("noon") to a int64: invalid syntax`,
		},
		{
			name: "clear names",
			seed: func(ctx context.Context, t *testing.T, state *Store) {
				fresh, err := naming.ClearSuccessorName("Desk", goodClear)
				must(t, err)
				must(t, state.PutClearName(ctx, goodClear, naming.ClearName{Inherited: "Desk", Name: fresh}, 1))
				must(t, state.SetMeta(ctx, clearNamePrefix+"broken", "broken-json", 2))
			},
			read: func(ctx context.Context, state *Store) (any, error) {
				names, err := state.ClearNames(ctx)
				ids := []string{}
				for id := range names {
					ids = append(ids, id)
				}
				return ids, err
			},
			want:    []string{goodClear},
			table:   "meta",
			skipped: "decode clear name broken: invalid character 'b' looking for beginning of value",
		},
		{
			name: "branch seats",
			seed: func(ctx context.Context, t *testing.T, state *Store) {
				must(t, state.RecordBranchSeat(ctx, "cc-1-2-3", "parent", 7))
				must(t, state.SetMeta(ctx, branchSeatPrefix, "orphan", 8))
			},
			read: func(ctx context.Context, state *Store) (any, error) {
				return state.BranchSeats(ctx)
			},
			want:    map[string]BranchSeat{"cc-1-2-3": {Socket: "cc-1-2-3", Parent: "parent", CreatedAt: 7}},
			table:   "meta",
			skipped: `branch seat key "branch-seat:" names no socket`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, recorder := obs.Test(t)
			state := openTestStore(t)
			test.seed(ctx, t, state)
			got, err := test.read(ctx, state)
			expect(t, "read", test.want)(got, err)
			var skips []string
			for _, record := range recorder.Records() {
				if record.Message != "fleet.row.skipped" {
					continue
				}
				table, _ := record.Field("table")
				text, _ := record.Field(obs.FieldErr)
				skips = append(skips, record.Level+" "+table.(string)+": "+text.(string))
			}
			if want := []string{"WARN " + test.table + ": " + test.skipped}; !reflect.DeepEqual(skips, want) {
				t.Fatalf("skip records = %q, want %q", skips, want)
			}
		})
	}
}
