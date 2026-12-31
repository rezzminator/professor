package chat

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestEndHerdrClosesOnlyItsSeat(t *testing.T) {
	stepEndClock(t)
	for _, scenario := range []struct {
		name, state, refusal string
		want                 int
	}{
		{name: "live", state: "live"},
		{name: "early startup without session", state: "failed"},
		{name: "lost missing pane", state: "lost", refusal: "pane_not_found", want: 1},
		{name: "failed missing pane", state: "failed", refusal: "pane_not_found", want: 1},
		{name: "close error", state: "live", refusal: "permission_denied", want: 1},
		{name: "end recorded long ago", state: "live", want: 0},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			testjail.Fleet(t)
			calls := make(chan nativeChatRequest, 8)
			var atClose func()
			socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
				if value, code, ok := nativeChatProof(req, "w6:p3"); ok {
					return value, code
				}
				atClose()
				calls <- req
				return map[string]any{"type": "ok"}, scenario.refusal
			})
			runtime, db, seat := nativeChatSeat(t, socket, scenario.state)
			seat = nativeChatHost(t, db, seat, true)
			seat.EndPending = true
			if scenario.name == "early startup without session" {
				seat.SessionID = ""
			}
			if scenario.name == "end recorded long ago" {
				seat.UpdatedAt = 1
			}
			if err := db.PutSeat(context.Background(), seat); err != nil {
				t.Fatal(err)
			}
			// The end's grace (gather's herdrEndGrace) runs from a stamp the closing worker renews.
			atClose = func() {
				current, found, err := db.Seat(context.Background(), seat.SeatID)
				if err != nil || !found || !current.EndPending || current.UpdatedAt <= 1 {
					t.Errorf("row at pane.close found=%v pending=%v updated=%d err=%v",
						found, current.EndPending, current.UpdatedAt, err)
				}
			}
			other := seat
			other.SeatID = "other-seat"
			other.SessionID = "other-session"
			other.HerdrPane = "w6:p4"
			if err := db.PutSeat(context.Background(), other); err != nil {
				t.Fatal(err)
			}
			// The ended seat's reload schedule record goes with it; its
			// reload log stays as the evidence of its last reload, and
			// another seat's files, a sibling name and an unrelated file stay.
			ended := []string{
				paths.SIDReloadHerdrPrefix + seat.SeatID + ".pid",
			}
			kept := []string{
				paths.SIDReloadHerdrPrefix + seat.SeatID + ".log",
				paths.SIDReloadHerdrPrefix + other.SeatID + ".pid",
				paths.SIDReloadHerdrPrefix + other.SeatID + ".log",
				paths.SIDReloadHerdrPrefix + seat.SeatID + "-2.log",
				"kill-exit-unrelated.log",
			}
			for _, name := range append(append([]string{}, ended...), kept...) {
				if err := os.WriteFile(filepath.Join(runtime.Paths.SIDDir, name), []byte("1 2\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			code := 0
			if err := endHerdrSteps(
				context.Background(),
				headless.Chat{
					Backend: "herdr",
					SeatID:  seat.SeatID,
					ID:      seat.SessionID,
					Socket:  socket,
					Pane:    seat.HerdrPane,
				},
				runtime.Paths,
				io.Discard,
			); err != nil {
				code = 1
			}
			if code != scenario.want {
				t.Fatalf("native worker code=%d want=%d", code, scenario.want)
			}

			_, found, err := db.Seat(context.Background(), seat.SeatID)
			if err != nil || found != (scenario.want != 0) {
				t.Fatalf("ended seat found=%v err=%v", found, err)
			}
			if _, found, err := db.Seat(context.Background(), other.SeatID); err != nil || !found {
				t.Fatalf("other seat found=%v err=%v", found, err)
			}
			if scenario.want == 0 {
				if _, err := db.ReadSeatRun(seat.SeatID); err == nil {
					t.Fatal("ended seat recipe still present")
				}
			}
			for _, name := range ended {
				_, err := os.Stat(filepath.Join(runtime.Paths.SIDDir, name))
				if gone := os.IsNotExist(err); gone != (scenario.want == 0) {
					t.Fatalf("%s gone=%v (stat err=%v), want gone=%v", name, gone, err, scenario.want == 0)
				}
			}
			for _, name := range kept {
				if _, err := os.Stat(filepath.Join(runtime.Paths.SIDDir, name)); err != nil {
					t.Fatalf("%s must stay: %v", name, err)
				}
			}
			select {
			case req := <-calls:
				if req.Method != "pane.close" || string(req.Params["pane_id"]) != `"w6:p3"` {
					t.Fatalf("close request=%+v", req)
				}
			default:
				t.Fatal("pane.close was not sent")
			}
		})
	}
}

// startObserver is a FakeRunner that looks before each start.
type startObserver struct {
	*deps.FakeRunner
	atStart func()
}

func (runner startObserver) Start(ctx context.Context, argv []string, opts deps.StartOptions) (deps.Process, error) {
	runner.atStart()
	return runner.FakeRunner.Start(ctx, argv, opts)
}

// TestScheduleHerdrEndRecordsOnlyAnEndItsWorkerCanFinish: Herdr may kill the seat host that schedules an end, and
// what it is starting, at any step, so no end is on record before its worker runs, nor when the worker never
// started or was hung up with the pane as it started. Escaped to the macOS journey twice, 2026-12: a killed
// chat's recorded end was never finished, and a scan called its seat lost.
func TestScheduleHerdrEndRecordsOnlyAnEndItsWorkerCanFinish(t *testing.T) {
	for _, scenario := range []struct {
		name            string
		refused, killed error // what Start and Wait answer
	}{
		{name: "the worker starts"},
		{name: "the worker cannot start", refused: errors.New("fixture: no process left")},
		{name: "the closing pane hangs the worker up as it starts", killed: errors.New("signal: hangup")},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			testjail.Fleet(t)
			socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
				value, code, _ := nativeChatProof(req, "w6:p3")
				return value, code
			})
			runtime, db, seat := nativeChatSeat(t, socket, "live")
			seat = nativeChatHost(t, db, seat, true)
			recorded := func() bool {
				t.Helper()
				current, found, err := db.Seat(context.Background(), seat.SeatID)
				if err != nil || !found {
					t.Fatalf("scheduled seat found=%v err=%v", found, err)
				}
				return current.EndPending
			}
			fake := &deps.FakeRunner{}
			fake.ScriptStart(nil, 4242, scenario.killed, scenario.refused)
			failure := cmp.Or(scenario.refused, scenario.killed)
			previous := endWorkerRunner
			t.Cleanup(func() { endWorkerRunner = previous })
			endWorkerRunner = startObserver{FakeRunner: fake, atStart: func() {
				if recorded() {
					t.Error("the end is on record before its worker runs")
				}
			}}
			err := ScheduleHerdrEnd(
				context.Background(), headless.Chat{ID: seat.SessionID, SeatID: seat.SeatID}, runtime,
			)
			if !errors.Is(err, failure) || len(fake.Starts()) != 1 {
				t.Fatalf("ScheduleHerdrEnd = %v after %d worker starts, want %v after 1",
					err, len(fake.Starts()), failure)
			}
			if got, want := recorded(), failure == nil; got != want {
				t.Fatalf("end on record = %v, want %v", got, want)
			}
		})
	}
}

func TestNativeEndRefusesAnUnrecordedEndAndKeepsRecoverableIntent(t *testing.T) {
	stepEndClock(t)
	for _, mode := range []string{"unrecorded", "unknown-close", "moved"} {
		t.Run(mode, func(t *testing.T) {
			testjail.Fleet(t)
			socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
				if mode == "unrecorded" {
					t.Errorf("an end nobody recorded asked Herdr for %s", req.Method)
				}
				pane := "w6:p3"
				if mode == "moved" {
					pane = "w9:p2"
				}
				if value, code, ok := nativeChatProof(req, pane); ok {
					return value, code
				}
				if req.Method == "pane.close" {
					if mode == "unknown-close" {
						return nil, "permission_denied"
					}
					if string(req.Params["pane_id"]) != `"w9:p2"` {
						t.Errorf("end used stale target: %s", req.Params["pane_id"])
					}
					return map[string]any{"type": "ok"}, ""
				}
				return nil, "unexpected_method"
			})
			runtime, db, seat := nativeChatSeat(t, socket, "live")
			seat = nativeChatHost(t, db, seat, true)
			seat.EndPending = mode != "unrecorded"
			if err := db.PutSeat(context.Background(), seat); err != nil {
				t.Fatal(err)
			}
			err := endHerdrSteps(
				context.Background(),
				headless.Chat{
					Backend: "herdr",
					SeatID:  seat.SeatID,
					ID:      seat.SessionID,
					Socket:  socket,
					Pane:    seat.HerdrPane,
				},
				runtime.Paths,
				io.Discard,
			)
			current, found, readErr := db.Seat(context.Background(), seat.SeatID)
			if mode == "moved" {
				if err != nil || found || readErr != nil {
					t.Fatalf("canonical end err=%v found=%v read=%v", err, found, readErr)
				}
			} else if err == nil || !found || readErr != nil || current.EndPending != seat.EndPending {
				t.Fatalf("unsafe end err=%v found=%v read=%v seat=%+v", err, found, readErr, current)
			}
		})
	}
}

func TestNativePendingEndReconcilesOnlyConfirmedDisappearance(t *testing.T) {
	stepEndClock(t)
	for _, reply := range []string{"absent", "present", "malformed", "transport"} {
		t.Run(reply, func(t *testing.T) {
			testjail.Fleet(t)
			socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
				if req.Method != "pane.list" {
					return nil, "unexpected_mutation"
				}
				switch reply {
				case "absent":
					return map[string]any{"type": "pane_list", "panes": []any{}}, ""
				case "present":
					return map[string]any{
						"type":  "pane_list",
						"panes": []any{testjail.HerdrPaneInfo("w6:p3")["pane"]},
					}, ""
				case "malformed":
					return map[string]any{"type": "ok"}, ""
				default:
					return nil, "permission_denied"
				}
			})
			runtime, db, seat := nativeChatSeat(t, socket, "live")
			seat = nativeChatHost(t, db, seat, false)
			seat.EndPending = true
			if err := db.PutSeat(context.Background(), seat); err != nil {
				t.Fatal(err)
			}
			err := endHerdrSteps(
				context.Background(),
				headless.Chat{Backend: "herdr", SeatID: seat.SeatID, ID: seat.SessionID},
				runtime.Paths,
				io.Discard,
			)
			current, found, readErr := db.Seat(context.Background(), seat.SeatID)
			if reply == "absent" {
				if err != nil || found || readErr != nil {
					t.Fatalf("pending disappearance not retired err=%v found=%v read=%v", err, found, readErr)
				}
			} else if err == nil || !found || !current.EndPending || readErr != nil {
				t.Fatalf(
					"unknown discarded pending owner err=%v found=%v seat=%+v read=%v",
					err,
					found,
					current,
					readErr,
				)
			}
		})
	}
}

func TestNativeEndScheduleReprovesDowngradedBinding(t *testing.T) {
	testjail.Fleet(t)
	socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
		if req.Method == "pane.list" {
			return map[string]any{
				"type":  "pane_list",
				"panes": []any{testjail.HerdrPaneInfo("w9:p8")["pane"]},
			}, ""
		}
		return nil, "unexpected_method"
	})
	runtime, db, seat := nativeChatSeat(t, socket, "live")
	seat = nativeChatHost(t, db, seat, true)
	seat.EndPending = true
	if err := db.PutSeat(context.Background(), seat); err != nil {
		t.Fatal(err)
	}
	err := ScheduleHerdrEnd(
		context.Background(),
		headless.Chat{ID: seat.SessionID, SeatID: seat.SeatID},
		runtime,
	)
	if err == nil {
		t.Fatalf("stale end_pending binding authorized the schedule")
	}
	current, found, readErr := db.Seat(context.Background(), seat.SeatID)
	if readErr != nil || !found || current != seat {
		t.Fatalf("stale owner not retained: %+v %v", current, readErr)
	}
}

// The native end worker's log (end-{seat}.log) is the only trace of a detached
// end: every step it takes lands in the steps writer, and a refusal lands as an
// error line, so an empty log never means "nothing happened".
func TestEndHerdrStepsLogEachStepAndTheFailure(t *testing.T) {
	stepEndClock(t)
	for _, scenario := range []struct {
		name, refusal string
		// ack is the pane.close result; closes drops the pane from pane.list
		// once the close arrives.
		ack    any
		closes bool
		want   []string
	}{
		{
			name: "success",
			want: []string{
				"seat read",
				"owner proved",
				"pane.close sending",
				"pane.close acknowledged",
				"seat retired",
			},
		},
		{
			name:    "refused close",
			refusal: "permission_denied",
			want: []string{
				"seat read",
				"owner proved",
				"pane.close sending",
				"pane.close failed",
			},
		},
		{
			// An unreadable ack is not a failed kill once the pane is gone.
			name:   "unreadable ack, pane gone",
			ack:    "closed",
			closes: true,
			want: []string{
				"seat read",
				"owner proved",
				"pane.close sending",
				"pane.close failed: decode Herdr pane close: json: cannot unmarshal string",
				"terminal absent confirmed after the close failure",
				"seat retired",
			},
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			testjail.Fleet(t)
			var closed atomic.Bool
			socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
				if req.Method == "pane.list" && closed.Load() {
					return map[string]any{"type": "pane_list", "panes": []any{}}, ""
				}
				if value, code, ok := nativeChatProof(req, "w6:p3"); ok {
					return value, code
				}
				closed.Store(scenario.closes)
				if scenario.ack != nil {
					return scenario.ack, scenario.refusal
				}
				return map[string]any{"type": "ok"}, scenario.refusal
			})
			runtime, db, seat := nativeChatSeat(t, socket, "live")
			seat = nativeChatHost(t, db, seat, true)
			seat.EndPending = true
			if err := db.PutSeat(context.Background(), seat); err != nil {
				t.Fatal(err)
			}
			var steps bytes.Buffer
			err := endHerdrSteps(
				context.Background(),
				headless.Chat{
					Backend: "herdr",
					SeatID:  seat.SeatID,
					ID:      seat.SessionID,
					Socket:  socket,
					Pane:    seat.HerdrPane,
				},
				runtime.Paths,
				&steps,
			)
			if (err != nil) != (scenario.refusal != "") {
				t.Fatalf("endHerdrSteps err=%v refusal=%q", err, scenario.refusal)
			}
			log := steps.String()
			last := -1
			for _, want := range scenario.want {
				index := strings.Index(log, want)
				if index < 0 || index < last {
					t.Fatalf("step %q missing or out of order in log:\n%s", want, log)
				}
				last = index
			}
			if scenario.refusal != "" && !strings.Contains(log, "permission_denied") {
				t.Fatalf("failure line lacks the refusal:\n%s", log)
			}
			if scenario.refusal != "" && strings.Contains(log, "seat retired") {
				t.Fatalf("a refused close logged retirement:\n%s", log)
			}
			if scenario.refusal != "" {
				// The retained intent makes the end worker's door retry the
				// close; its log names the failure once.
				var workerLog bytes.Buffer
				err := EndNativeWorker(context.Background(), seat.SeatID, runtime.Paths, &workerLog)
				if err == nil || strings.Count(workerLog.String(), "(intent retained)") != 1 {
					t.Fatalf("end worker err=%v, want a failure and one failure line:\n%s", err, &workerLog)
				}
			}
		})
	}
}
