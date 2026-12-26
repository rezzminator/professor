package paint

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// A scratch fleet with one dead-supervisor native seat; its Herdr socket has no listener, ending scan dials.
type herdrRunFixture struct {
	socket  string
	runtime pfmconfig.Runtime
	run     *herdrIndicatorRun
	target  headless.Chat
	pane    herdr.TabPane
	warn    *bytes.Buffer
}

func newHerdrRunFixture(t *testing.T) herdrRunFixture {
	t.Helper()
	testjail.Fleet(t)
	runtime := got(pfmconfig.RuntimeOrDefault(nil))(t)
	ctx := context.Background()
	socket := filepath.Join(t.TempDir(), "herdr.sock")
	db := fleetdb.OpenSharedState(ctx, runtime.Paths)
	if err := db.PutSeat(ctx, fleetdb.Seat{
		SeatID: "seat1", SessionID: "s1", Engine: "cc", Backend: "herdr",
		HerdrSocket: socket, HerdrPane: "w1:p1", HerdrWorkspace: "w1", HerdrTerminalID: "term1",
		State: "live", SeatHostPID: 4_000_000, SeatHostStart: 1,
	}); err != nil {
		t.Fatal(err)
	}
	must(t, db.Close())
	warn := &bytes.Buffer{}
	run := got(newHerdrIndicatorRun(&runtime, warn, warn, scanningHost()))(t)
	t.Cleanup(func() {
		if err := run.held.Close(); err != nil {
			t.Errorf("close the run's store: %v", err)
		}
	})
	focused := false
	return herdrRunFixture{
		socket:  socket,
		runtime: runtime,
		run:     run,
		target: headless.Chat{
			ID:      "s1",
			SeatID:  "seat1",
			Backend: "herdr",
			Socket:  socket,
			Pane:    "w1:p1",
			Live:    true,
		},
		pane: herdr.TabPane{
			Pane: "w1:p1", Terminal: "term1", Tab: "w1:t1", Workspace: "w1", Focused: &focused,
			Session: []byte(`{"source":"pfm","agent":"claude","kind":"id","value":"s1"}`),
		},
		warn: warn,
	}
}

// tick is one half-period: pane proof and tab validation; every scanEvery-th also reads fleet and views.
func (fixture *herdrRunFixture) tick(
	ctx context.Context,
	t *testing.T,
	tick, scanEvery int,
	views *[]herdr.TabDecoration,
) {
	t.Helper()
	if tick%scanEvery == 0 {
		if _, err := fixture.run.provider.scan(ctx); err != nil {
			t.Fatalf("scan: %v (warnings %q)", err, fixture.warn)
		}
		got, err := fixture.run.reader.views(ctx, fixture.target, fixture.socket, []herdr.TabPane{fixture.pane})
		if err != nil || len(got) != 1 || got[0].State != headless.StateDead {
			t.Fatalf("views = %+v, %v; want the dead native tab (warnings %q)", got, err, fixture.warn)
		}
		*views = got
	}
	if err := fixture.run.provePane(ctx, fixture.socket, "w1:p1"); err == nil || errors.Is(err, herdr.ErrNotFleetPane) {
		t.Fatalf("pane proof = %v; want the owner's retired supervisor unproved, never a non-fleet pane", err)
	}
	if valid, err := (*views)[0].Validate(ctx); err != nil || !valid {
		t.Fatalf("validate = %t, %v; want the tab still valid (warnings %q)", valid, err, fixture.warn)
	}
}

// opens counts the SQLite door's open records by kind and database.
func (fixture *herdrRunFixture) opens(recorder *obs.Recorder) map[string]int {
	names := map[string]string{fixture.runtime.Paths.CacheDB: "cache", fixture.runtime.Paths.StateDB: "state"}
	opens := map[string]int{}
	for _, record := range recorder.Records() {
		if record.Message != "db.open" {
			continue
		}
		name, ok := names[fmt.Sprint(record.Fields["path"])]
		if !ok {
			name = fmt.Sprint(record.Fields["path"])
		}
		opens[fmt.Sprintf("%v %s", record.Fields["kind"], name)]++
	}
	return opens
}

// indexReads counts selects on transcripts and rollouts, with the rows each returned.
func indexReads(recorder *obs.Recorder) map[string]int {
	reads := map[string]int{}
	for _, record := range recorder.Records() {
		table := fmt.Sprint(record.Fields["table"])
		if record.Message != "db.statement" || record.Fields["op"] != "select" ||
			(table != "transcripts" && table != "rollouts") {
			continue
		}
		reads[fmt.Sprintf("%s rows=%v", table, record.Fields["rows"])]++
	}
	return reads
}

// One store per run across ticks, reopened only on a replaced state file; 4 read-only opens a scan.
func TestHerdrIndicatorRunHoldsItsStoreAcrossTicks(t *testing.T) {
	fixture := newHerdrRunFixture(t)
	ctx, recorder := obs.Test(t)
	var views []herdr.TabDecoration
	for tick := range 100 {
		fixture.tick(ctx, t, tick, 20, &views)
	}
	want := map[string]int{"store cache": 1, "store state": 1, "readonly state": 20}
	if got := fixture.opens(recorder); !reflect.DeepEqual(got, want) {
		t.Fatalf("opens over 100 ticks = %v, want %v", got, want)
	}
	// Five scans read the index tables whole once; later ones only ask whether anything was written.
	wantReads := map[string]int{"transcripts rows=0": 1, "rollouts rows=0": 1, "rollouts rows=<nil>": 1}
	if got := indexReads(recorder); !reflect.DeepEqual(got, wantReads) {
		t.Fatalf("index table reads over 100 ticks = %v, want %v", got, wantReads)
	}
	// Memory-served SQLite holds nothing; hold the file so the new one cannot take the freed inode.
	holder := got(os.Open(fixture.runtime.Paths.StateDB))(t)
	t.Cleanup(func() {
		if err := holder.Close(); err != nil {
			t.Errorf("close the replaced state's holder: %v", err)
		}
	})
	must(t, os.Remove(fixture.runtime.Paths.StateDB))
	if _, found, err := fixture.run.reader.seat(ctx, "s1", "seat1"); err != nil || found {
		t.Fatalf(
			"seat after the shared state was replaced: found=%t err=%v; want the new, empty state read",
			found,
			err,
		)
	}
	want = map[string]int{"store cache": 2, "store state": 2, "readonly state": 20}
	if got := fixture.opens(recorder); !reflect.DeepEqual(got, want) {
		t.Fatalf("opens after the shared state was replaced = %v, want %v", got, want)
	}
}
