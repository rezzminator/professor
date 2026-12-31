package chat

import (
	"cmp"
	"context"
	"errors"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// hangupExit is the exit of a process a hangup killed, as *exec.ExitError tells it.
type hangupExit struct{}

func (hangupExit) Error() string { return "signal: hangup" }
func (hangupExit) Sys() any      { return syscall.WaitStatus(syscall.SIGHUP) }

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
// started or was hung up with the pane as it started. The host must tell that hangup from a fault. Escaped to the
// macOS journey three times, 2026-12: a killed chat's recorded end was never finished and a scan called its seat
// lost, twice; a hangup was logged as an error, once.
func TestScheduleHerdrEndRecordsOnlyAnEndItsWorkerCanFinish(t *testing.T) {
	for _, scenario := range []struct {
		name            string
		refused, killed error // what Start and Wait answer
	}{
		{name: "the worker starts"},
		{name: "the worker cannot start", refused: errors.New("fixture: no process left")},
		{name: "the closing pane hangs the worker up as it starts", killed: hangupExit{}},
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
			if got, want := errors.Is(err, ErrPaneHungUp), scenario.killed != nil; got != want {
				t.Fatalf("ScheduleHerdrEnd = %v, hung up with the pane = %v, want %v", err, got, want)
			}
			if got, want := recorded(), failure == nil; got != want {
				t.Fatalf("end on record = %v, want %v", got, want)
			}
		})
	}
}
