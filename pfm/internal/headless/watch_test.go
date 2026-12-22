package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// autoClock is a fake clock a watch drives by itself: every timer the watch
// arms advances the clock by its duration and fires at once, so a poll held to
// MinPoll costs no wall time, and armed records each wait it was asked for.
type autoClock struct {
	*clock.Fake
	mu    sync.Mutex
	armed []time.Duration
}

// newAutoClock starts on the poll grid (NextTick), so every wait it arms is a
// whole poll.
func newAutoClock() *autoClock {
	step := int64(MinPoll)
	return &autoClock{Fake: clock.NewFake(time.Unix(0, time.Now().UnixNano()/step*step))}
}

func (auto *autoClock) NewTimer(duration time.Duration) clock.Timer {
	timer := auto.Fake.NewTimer(duration)
	auto.mu.Lock()
	auto.armed = append(auto.armed, duration)
	auto.mu.Unlock()
	auto.Advance(duration)
	return timer
}

func (auto *autoClock) waits() []time.Duration {
	auto.mu.Lock()
	defer auto.mu.Unlock()
	return append([]time.Duration(nil), auto.armed...)
}

// fakeStep is one Inspect answer.
type fakeStep struct {
	status Status
	err    error
}

func working(last string) fakeStep { return fakeStep{status: Status{State: StateWorking, Last: last}} }
func blocked() fakeStep            { return fakeStep{status: Status{State: StateBlocked}} }
func idleFor(seconds int64, last string) fakeStep {
	return fakeStep{status: Status{State: StateIdle, IdleSeconds: seconds, Last: last}}
}

func erroredFor(seconds int64, kind string) fakeStep {
	return fakeStep{status: Status{State: StateError, IdleSeconds: seconds, Error: kind}}
}
func gone() fakeStep { return fakeStep{status: Status{State: StateDead}} }

// quietFor is a working seat whose transcript has been unchanged for seconds.
func quietFor(seconds int64, last string) fakeStep {
	return fakeStep{status: Status{State: StateWorking, QuietSeconds: seconds, Last: last}}
}

// fakeSeats scripts Resolve and Inspect per seat name: the Nth Inspect of a
// seat answers its Nth step, and the last step repeats.
type fakeSeats struct {
	mu         sync.Mutex
	steps      map[string][]fakeStep
	calls      map[string]int
	resolves   map[string]int
	missing    map[string]bool
	resolveErr map[string]error
	// resolveErrAt fails a name's lookups by number, counted from 1.
	resolveErrAt map[string]map[int]error
}

func newFakeSeats(steps map[string][]fakeStep) *fakeSeats {
	return &fakeSeats{
		steps:        steps,
		calls:        map[string]int{},
		resolves:     map[string]int{},
		missing:      map[string]bool{},
		resolveErr:   map[string]error{},
		resolveErrAt: map[string]map[int]error{},
	}
}

func (seats *fakeSeats) resolve(_ context.Context, name string) (Chat, bool, error) {
	seats.mu.Lock()
	defer seats.mu.Unlock()
	seats.resolves[name]++
	if err := seats.resolveErr[name]; err != nil {
		return Chat{}, false, err
	}
	if err := seats.resolveErrAt[name][seats.resolves[name]]; err != nil {
		return Chat{}, false, err
	}
	if seats.missing[name] {
		return Chat{}, false, nil
	}
	return Chat{Name: name, Live: true}, true, nil
}

func (seats *fakeSeats) inspect(_ context.Context, chat Chat, _ time.Time) (Status, error) {
	seats.mu.Lock()
	defer seats.mu.Unlock()
	steps := seats.steps[chat.Name]
	if len(steps) == 0 {
		return Status{}, fmt.Errorf("fake: no steps for %q", chat.Name)
	}
	index := min(seats.calls[chat.Name], len(steps)-1)
	seats.calls[chat.Name]++
	step := steps[index]
	step.status.Name = chat.Name
	return step.status, step.err
}

func (seats *fakeSeats) inspected(name string) int {
	seats.mu.Lock()
	defer seats.mu.Unlock()
	return seats.calls[name]
}

// runFleet runs a watch under a deadline and returns its lines. build gets the
// cancel func so a fake List can end a glob watch after N polls.
func runFleet(
	t *testing.T,
	build func(cancel context.CancelFunc) FleetWatcher,
	options WatchOptions,
) ([]string, WatchResult, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(testwait.Context(t))
	defer cancel()
	options.Poll = time.Millisecond
	var out bytes.Buffer
	watcher := build(cancel)
	if watcher.Clock == nil {
		watcher.Clock = newAutoClock()
	}
	result, err := watcher.Watch(ctx, options, &out)
	trimmed := strings.TrimSpace(out.String())
	if trimmed == "" {
		return nil, result, err
	}
	return strings.Split(trimmed, "\n"), result, err
}

func namedFleet(seats *fakeSeats, targets ...string) func(context.CancelFunc) FleetWatcher {
	return func(context.CancelFunc) FleetWatcher {
		return FleetWatcher{Targets: targets, Resolve: seats.resolve, Inspect: seats.inspect}
	}
}

func assertLines(t *testing.T, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lines =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// listingAt scripts List by poll number (1-based) and cancels the watch after
// stopAt polls, once that poll's listing has been handed over.
func listingAt(
	cancel context.CancelFunc,
	stopAt int,
	at func(poll int) ([]Chat, error),
) func(context.Context) ([]Chat, error) {
	poll := 0
	return func(context.Context) ([]Chat, error) {
		poll++
		if poll >= stopAt {
			cancel()
		}
		return at(poll)
	}
}

func liveChat(name string) Chat { return Chat{Name: name, Live: true} }

func TestFleetWatchTwoNamedTargetsEndIndependently(t *testing.T) {
	for _, testCase := range []struct {
		name        string
		transitions bool
		want        []string
	}{
		{"legacy", false, []string{"EXIT a", "IDLE b idle_seconds=5", "EXIT b"}},
		{"transitions", true, []string{
			"SEEN a working", "SEEN b working", "EXIT a", "IDLE b idle_seconds=5", "EXIT b",
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			seats := newFakeSeats(map[string][]fakeStep{
				"a": {working("x"), gone()},
				"b": {working("x"), working("x"), idleFor(5, "y"), idleFor(5, "y"), gone()},
			})
			var exits []string
			lines, result, err := runFleet(t, namedFleet(seats, "a", "b"), WatchOptions{
				Transitions: testCase.transitions,
				OnExit:      func(status Status) error { exits = append(exits, status.Name); return nil },
			})
			if err != nil {
				t.Fatalf("Watch() error = %v", err)
			}
			assertLines(t, lines, testCase.want)
			if !reflect.DeepEqual(exits, []string{"a", "b"}) {
				t.Fatalf("OnExit seats = %v, want [a b]", exits)
			}
			if result.Ended["a"].State != StateDead || result.Ended["b"].State != StateDead || len(result.Errors) != 0 {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func TestWatcherReturnsTheOriginalErrorAfterPrintingIt(t *testing.T) {
	cause := errors.New("scan\nfailed")
	var out bytes.Buffer
	_, err := Watcher{
		Name: "seat",
		Resolve: func(context.Context) (Chat, bool, error) {
			return Chat{}, false, cause
		},
		Clock: newAutoClock(),
	}.Watch(context.Background(), WatchOptions{Poll: time.Millisecond}, &out)
	if !errors.Is(err, cause) {
		t.Fatalf("Watch() error = %v, want the resolver's own", err)
	}
	if out.String() != "ERROR seat scan failed\n" {
		t.Fatalf("output = %q", out.String())
	}
}

func TestTransitionsQuietMonitorCarriesAnswerWithoutWorking(t *testing.T) {
	seats := newFakeSeats(map[string][]fakeStep{
		"x": {idleFor(7, "first"), working("first"), working("first"), idleFor(1, "second"), gone()},
	})
	// A one-section reply ends on its lone Verdict; a sectioned one ends on the
	// Ultimate verdict that follows its section verdicts.
	answers := []string{
		"Heading\n\n**Verdict:** DONE with a \"quote\"\nAnother line",
		"First\n\n**Verdict:** first section\n\nSecond\n\n**Verdict:** second section\n\n# Ultimate verdict: BOTH done\n",
	}
	calls := 0
	lines, _, err := runFleet(t, namedFleet(seats, "x"), WatchOptions{
		Transitions: true, NoWorking: true,
		Answer: func(_ context.Context, chat Chat) (string, error) {
			if chat.Name != "x" {
				return "", fmt.Errorf("unexpected chat %q", chat.Name)
			}
			if calls >= len(answers) {
				return "", fmt.Errorf("unexpected answer read %d", calls+1)
			}
			calls++
			return answers[calls-1], nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertLines(t, lines, []string{
		`SEEN x idle idle_seconds=7 answer="**Verdict:** DONE with a \"quote\""`,
		`IDLE x idle_seconds=1 answer="# Ultimate verdict: BOTH done"`,
		"EXIT x",
	})
}

func TestTransitionsQuietMonitorReportsAnswerFailuresAndCapsText(t *testing.T) {
	for _, testCase := range []struct {
		name string
		text string
		err  error
		want string
	}{
		{"read failed", "", errors.New("read transcript: denied\nagain"), `answer_error="read transcript: denied again"`},
		{"no answer", "  \n\t", nil, `answer_error="empty answer"`},
		{"first line and cap", strings.Repeat("é", 205), nil, `answer="` + strings.Repeat("é", 199) + `…"`},
		{
			"lone waiting line", "Heading\n\nBody\n\n**Waiting:** foreman still building\n", nil,
			`answer="**Waiting:** foreman still building"`,
		},
		{
			"waiting line after section verdicts",
			"First\n\n**Verdict:** first section\n\nSecond\n\n**Verdict:** second\n\n# Waiting: foreman still building\n",
			nil, `answer="# Waiting: foreman still building"`,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			seats := newFakeSeats(map[string][]fakeStep{"x": {working("before"), idleFor(2, "after"), gone()}})
			lines, _, err := runFleet(t, namedFleet(seats, "x"), WatchOptions{
				Transitions: true, NoWorking: true,
				Answer: func(context.Context, Chat) (string, error) { return testCase.text, testCase.err },
			})
			if err != nil {
				t.Fatal(err)
			}
			assertLines(t, lines, []string{"SEEN x working", "IDLE x idle_seconds=2 " + testCase.want, "EXIT x"})
		})
	}
}

func TestTransitionsAnnounceEachChangeOnce(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		steps []fakeStep
		after time.Duration
		want  []string
	}{
		{
			"idle working blocked idle",
			[]fakeStep{idleFor(9, "a"), working("a"), working("a"), blocked(), blocked(), idleFor(4, "b"), idleFor(4, "b"), gone()},
			0,
			[]string{
				"SEEN x idle idle_seconds=9", "WORKING x", "BLOCKED x", "IDLE x idle_seconds=4", "EXIT x",
			},
		},
		{
			"a seat idle at first sight is quiet until it works",
			[]fakeStep{idleFor(7, "a"), idleFor(8, "a"), idleFor(9, "a"), gone()},
			0,
			[]string{"SEEN x idle idle_seconds=7", "EXIT x"},
		},
		{
			"a seat idle at first sight announces its next rest",
			[]fakeStep{idleFor(7, "a"), working("a"), idleFor(1, "b"), gone()},
			0,
			[]string{"SEEN x idle idle_seconds=7", "WORKING x", "IDLE x idle_seconds=1", "EXIT x"},
		},
		{
			"a rest waits for idle-after",
			[]fakeStep{working("a"), idleFor(1, "b"), idleFor(2, "b"), idleFor(6, "b"), gone()},
			5 * time.Second,
			[]string{"SEEN x working", "IDLE x idle_seconds=6", "EXIT x"},
		},
		{
			"an errored turn carries its kind",
			[]fakeStep{working("a"), erroredFor(3, "server_error"), gone()},
			0,
			[]string{"SEEN x working", "IDLE x idle_seconds=3 error=server_error", "EXIT x"},
		},
		{
			"a first-sight error names its kind",
			[]fakeStep{erroredFor(3, "server_error"), gone()},
			0,
			[]string{"SEEN x error idle_seconds=3 error=server_error", "EXIT x"},
		},
		{
			"a turn that began and ended between polls",
			[]fakeStep{idleFor(1, "a"), idleFor(1, "a"), idleFor(1, "b"), gone()},
			0,
			[]string{"SEEN x idle idle_seconds=1", "WORKING x", "IDLE x idle_seconds=1", "EXIT x"},
		},
		{
			"a missed turn whose rest is still young",
			[]fakeStep{idleFor(10, "a"), idleFor(1, "b"), idleFor(6, "b"), gone()},
			5 * time.Second,
			[]string{"SEEN x idle idle_seconds=10", "WORKING x", "IDLE x idle_seconds=6", "EXIT x"},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			seats := newFakeSeats(map[string][]fakeStep{"x": testCase.steps})
			lines, _, err := runFleet(t, namedFleet(seats, "x"), WatchOptions{
				Transitions: true,
				IdleAfter:   testCase.after,
			})
			if err != nil {
				t.Fatalf("Watch() error = %v", err)
			}
			assertLines(t, lines, testCase.want)
		})
	}
}

// TestTransitionsAnnounceAQuietSeatOnce pins --quiet-after: a working seat
// whose transcript sat unchanged for QuietAfter is QUIET once, WORKING again
// when the transcript moves, and never quiet while QuietAfter is zero.
func TestTransitionsAnnounceAQuietSeatOnce(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		steps []fakeStep
		quiet time.Duration
		want  []string
	}{
		{
			"quiet at the bound, not before",
			[]fakeStep{quietFor(0, "a"), quietFor(9, "a"), quietFor(10, "a"), quietFor(12, "a"), gone()},
			10 * time.Second,
			[]string{"SEEN x working", "QUIET x quiet_seconds=10", "EXIT x"},
		},
		{
			"working again after the transcript moves",
			[]fakeStep{quietFor(0, "a"), quietFor(10, "a"), quietFor(11, "a"), quietFor(0, "b"), quietFor(10, "b"), gone()},
			10 * time.Second,
			[]string{"SEEN x working", "QUIET x quiet_seconds=10", "WORKING x", "QUIET x quiet_seconds=10", "EXIT x"},
		},
		{
			"a seat quiet at first sight",
			[]fakeStep{quietFor(30, "a"), quietFor(31, "a"), quietFor(0, "b"), gone()},
			10 * time.Second,
			[]string{"SEEN x working quiet_seconds=30", "WORKING x", "EXIT x"},
		},
		{
			"a quiet seat that answers is idle",
			[]fakeStep{quietFor(0, "a"), quietFor(10, "a"), idleFor(1, "b"), gone()},
			10 * time.Second,
			[]string{"SEEN x working", "QUIET x quiet_seconds=10", "IDLE x idle_seconds=1", "EXIT x"},
		},
		{
			"a working seat says when its turn began",
			[]fakeStep{
				{status: Status{State: StateWorking, TurnStartedAt: "2026-01-01T01:00:00Z", StateSource: "screen"}},
				{status: Status{State: StateBlocked}},
				{status: Status{State: StateWorking, TurnStartedAt: "2026-01-01T02:00:00Z"}},
				{status: Status{State: StateWorking, TurnStartedAt: "2026-01-01T02:00:00Z", QuietSeconds: 20}},
				gone(),
			},
			10 * time.Second,
			[]string{
				`SEEN x working state_source="screen" turn_started_at=2026-01-01T01:00:00Z`, "BLOCKED x",
				"WORKING x turn_started_at=2026-01-01T02:00:00Z", "QUIET x quiet_seconds=20", "EXIT x",
			},
		},
		{
			"off when QuietAfter is zero",
			[]fakeStep{quietFor(0, "a"), quietFor(900, "a"), gone()},
			0,
			[]string{"SEEN x working", "EXIT x"},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			seats := newFakeSeats(map[string][]fakeStep{"x": testCase.steps})
			lines, _, err := runFleet(t, namedFleet(seats, "x"), WatchOptions{
				Transitions: true,
				QuietAfter:  testCase.quiet,
			})
			if err != nil {
				t.Fatalf("Watch() error = %v", err)
			}
			assertLines(t, lines, testCase.want)
		})
	}
}

func TestTransitionsSeenNotAliveEndsTheTargetQuietly(t *testing.T) {
	for _, testCase := range []struct {
		name  string
		setup func(*fakeSeats)
		want  string
		state string
	}{
		{"not found", func(seats *fakeSeats) { seats.missing["x"] = true }, "SEEN x not-found", StateMissing},
		{"dead", func(seats *fakeSeats) { seats.steps["x"] = []fakeStep{gone()} }, "SEEN x dead", StateDead},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			seats := newFakeSeats(map[string][]fakeStep{})
			testCase.setup(seats)
			exits := 0
			lines, result, err := runFleet(t, namedFleet(seats, "x"), WatchOptions{
				Transitions: true,
				OnExit:      func(Status) error { exits++; return nil },
			})
			if err != nil {
				t.Fatalf("Watch() error = %v", err)
			}
			assertLines(t, lines, []string{testCase.want})
			if exits != 0 || result.Ended["x"].State != testCase.state {
				t.Fatalf("exits = %d, Ended = %#v", exits, result.Ended)
			}
		})
	}
}

func TestLegacyBlockedResetsTheRestLikeWorking(t *testing.T) {
	seats := newFakeSeats(map[string][]fakeStep{
		"x": {idleFor(1, "a"), blocked(), idleFor(1, "a"), idleFor(2, "a"), gone()},
	})
	lines, _, err := runFleet(t, namedFleet(seats, "x"), WatchOptions{})
	if err != nil {
		t.Fatalf("Watch() error = %v", err)
	}
	assertLines(t, lines, []string{"IDLE x idle_seconds=1", "IDLE x idle_seconds=1", "EXIT x"})
}

func TestOnceEndsEachTargetAtItsOwnIdle(t *testing.T) {
	for _, transitions := range []bool{false, true} {
		t.Run(fmt.Sprintf("transitions=%v", transitions), func(t *testing.T) {
			seats := newFakeSeats(map[string][]fakeStep{
				"a": {working("a"), idleFor(2, "b")},
				"b": {working("a"), working("a"), working("a"), idleFor(4, "b")},
			})
			var idled []string
			lines, result, err := runFleet(t, namedFleet(seats, "a", "b"), WatchOptions{
				Once:        true,
				Transitions: transitions,
				OnIdle:      func(status Status) error { idled = append(idled, status.Name); return nil },
			})
			if err != nil {
				t.Fatalf("Watch() error = %v", err)
			}
			want := []string{"IDLE a idle_seconds=2", "IDLE b idle_seconds=4"}
			if transitions {
				want = []string{"SEEN a working", "SEEN b working", "IDLE a idle_seconds=2", "IDLE b idle_seconds=4"}
			}
			assertLines(t, lines, want)
			if !reflect.DeepEqual(idled, []string{"a", "b"}) {
				t.Fatalf("OnIdle seats = %v, want [a b]", idled)
			}
			if seats.inspected("a") != 2 || !result.Ended["a"].Alive() || !result.Ended["b"].Alive() {
				t.Fatalf("a was inspected %d times after it ended, want 2; Ended = %#v",
					seats.inspected("a"), result.Ended)
			}
		})
	}
}

func TestSeenSnapshotIsNotAnIdleLineForOnce(t *testing.T) {
	seats := newFakeSeats(map[string][]fakeStep{"x": {idleFor(7, "a"), working("a"), idleFor(1, "b")}})
	idles := 0
	lines, result, err := runFleet(t, namedFleet(seats, "x"), WatchOptions{
		Once:        true,
		Transitions: true,
		OnIdle:      func(Status) error { idles++; return nil },
	})
	if err != nil {
		t.Fatalf("Watch() error = %v", err)
	}
	assertLines(t, lines, []string{"SEEN x idle idle_seconds=7", "WORKING x", "IDLE x idle_seconds=1"})
	if idles != 1 || result.Ended["x"].IdleSeconds != 1 {
		t.Fatalf("idles = %d, Ended = %#v", idles, result.Ended)
	}
}

func TestFleetWatchRunsHooksPerTargetAndNeverOnSnapshotsOrErrors(t *testing.T) {
	seats := newFakeSeats(map[string][]fakeStep{
		"idler": {idleFor(1, "a")},
		"quits": {working("a"), gone()},
	})
	seats.resolveErr["broken"] = errors.New("boom")
	var idled, exited []string
	lines, _, err := runFleet(t, namedFleet(seats, "idler", "quits", "broken"), WatchOptions{
		Once:   true,
		OnIdle: func(status Status) error { idled = append(idled, status.Name); return nil },
		OnExit: func(status Status) error { exited = append(exited, status.Name); return nil },
	})
	if err != nil {
		t.Fatalf("Watch() error = %v", err)
	}
	assertLines(t, lines, []string{"IDLE idler idle_seconds=1", "ERROR broken boom", "EXIT quits"})
	if !reflect.DeepEqual(idled, []string{"idler"}) || !reflect.DeepEqual(exited, []string{"quits"}) {
		t.Fatalf("idle hooks = %v, exit hooks = %v", idled, exited)
	}
}

func TestFleetWatchWriteFailureIsTheReturnedError(t *testing.T) {
	seats := newFakeSeats(map[string][]fakeStep{"x": {gone()}})
	_, err := FleetWatcher{
		Targets: []string{"x"},
		Resolve: seats.resolve,
		Inspect: seats.inspect,
		Clock:   newAutoClock(),
	}.
		Watch(
			context.Background(),
			WatchOptions{Poll: time.Millisecond},
			failingWriter{},
		)
	if err == nil || err.Error() != "watch: write event line: pipe closed" {
		t.Fatalf("Watch() error = %v, want the write failure", err)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("pipe closed") }

// Neither watch mode announces a Codex seat IDLE through a quiet gap inside a
// turn (seat account-sync-4-a read IDLE between tool calls while its screen
// said Working); the turn's task_complete or turn_aborted is what IDLE waits on.
func TestWatchHoldsIdleForACodexTurnUntilItsEndRecord(t *testing.T) {
	const endPoll, stopPoll = 4, 7
	now := time.Date(2026, 10, 2, 18, 22, 0, 0, time.UTC)
	stamp := now.Add(-10 * time.Minute)
	for _, ending := range []struct{ name, line string }{
		{"task_complete", codexTurnCompleteLine},
		{"turn_aborted", codexAbortLine},
	} {
		for _, transitions := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s transitions=%t", ending.name, transitions), func(t *testing.T) {
				rollout := writeChat(t, codexTurnStartLine, codexUserLine, codexAssistantLine)
				if err := os.Chtimes(rollout, stamp, stamp); err != nil {
					t.Fatal(err)
				}
				seat := Chat{Name: "cx", Engine: pfmengine.Codex, Path: rollout, Live: true}
				polls := 0
				var idlePolls []int
				lines, _, err := runFleet(t, func(cancel context.CancelFunc) FleetWatcher {
					return FleetWatcher{
						Targets: []string{"cx"},
						Resolve: func(context.Context, string) (Chat, bool, error) { return seat, true, nil },
						Inspect: func(ctx context.Context, chat Chat, at time.Time) (Status, error) {
							polls++
							if polls == endPoll {
								appendCodexTurnEnd(t, rollout, ending.line, stamp)
							}
							if polls >= stopPoll {
								cancel()
							}
							return Inspect(ctx, chat, at)
						},
						Now: func() time.Time { return now },
					}
				}, WatchOptions{
					IdleAfter:   time.Second,
					Transitions: transitions,
					OnIdle:      func(Status) error { idlePolls = append(idlePolls, polls); return nil },
				})
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("Watch() error = %v, want context.Canceled", err)
				}
				want := []string{"IDLE cx idle_seconds=600"}
				if transitions {
					want = append([]string{"SEEN cx working"}, want...)
				}
				assertLines(t, lines, want)
				if !reflect.DeepEqual(idlePolls, []int{endPoll}) {
					t.Fatalf("IDLE fired at polls %v, want only at poll %d, when the turn ended", idlePolls, endPoll)
				}
			})
		}
	}
}

func appendCodexTurnEnd(t *testing.T, rollout, line string, stamp time.Time) {
	t.Helper()
	file, err := os.OpenFile(rollout, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(rollout, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

// TestPollFloorHoldsEveryRequestToMinPoll: a poll below MinPoll, zero and
// negative included, runs at MinPoll; anything at or above it runs as asked.
func TestPollFloorHoldsEveryRequestToMinPoll(t *testing.T) {
	t.Parallel()
	for _, testCase := range []struct {
		requested, want time.Duration
	}{
		{-time.Second, MinPoll},
		{0, MinPoll},
		{time.Millisecond, MinPoll},
		{MinPoll - time.Nanosecond, MinPoll},
		{MinPoll, MinPoll},
		{15 * time.Second, 15 * time.Second},
	} {
		if got := PollFloor(testCase.requested); got != testCase.want {
			t.Errorf("PollFloor(%v) = %v, want %v", testCase.requested, got, testCase.want)
		}
	}
}

// TestFleetWatchPollsOnTheSharedGrid: a watch started between ticks polls at
// once, then on the multiples of its poll since the Unix epoch, so watches
// started apart poll together; each poll's discovery is told the earliest
// moment a shared fleet view may come from — its tick, or its own start.
func TestFleetWatchPollsOnTheSharedGrid(t *testing.T) {
	t.Parallel()
	seats := newFakeSeats(map[string][]fakeStep{"x": {working("a"), working("a"), gone()}})
	auto := newAutoClock()
	start := auto.Now().Add(3500 * time.Millisecond)
	auto.Advance(3500 * time.Millisecond)
	var sinces []time.Time
	discover := func(since time.Time) Discovery {
		sinces = append(sinces, since)
		return Discovery{Resolve: seats.resolve}
	}
	var out bytes.Buffer
	_, err := FleetWatcher{Targets: []string{"x"}, Discover: discover, Inspect: seats.inspect, Clock: auto}.
		Watch(context.Background(), WatchOptions{}, &out)
	if err != nil {
		t.Fatalf("Watch() error = %v", err)
	}
	firstTick := start.Add(MinPoll - 3500*time.Millisecond)
	wantWaits := []time.Duration{MinPoll - 3500*time.Millisecond, MinPoll}
	wantSinces := []time.Time{start, firstTick, firstTick.Add(MinPoll)}
	if waits := auto.waits(); !slices.Equal(waits, wantWaits) {
		t.Fatalf("armed %v, want %v: the first wait to the next tick, then whole polls", waits, wantWaits)
	}
	if !slices.EqualFunc(sinces, wantSinces, time.Time.Equal) {
		t.Fatalf("discoveries since %v, want %v", sinces, wantSinces)
	}
	for _, since := range sinces[1:] {
		if since.UnixNano()%int64(MinPoll) != 0 {
			t.Fatalf("poll since %v is off the %v grid", since, MinPoll)
		}
	}
}

func TestNextTickIsTheNextGridInstant(t *testing.T) {
	t.Parallel()
	base := time.Unix(1_700_000_000, 0)
	for _, test := range []struct {
		now  time.Time
		poll time.Duration
		want time.Time
	}{
		{base, MinPoll, base.Add(MinPoll)},
		{base.Add(time.Nanosecond), MinPoll, base.Add(MinPoll)},
		{base.Add(MinPoll - time.Nanosecond), MinPoll, base.Add(MinPoll)},
		{base.Add(time.Second), 12 * time.Second, time.Unix(1_700_000_004, 0)},
	} {
		if got := NextTick(test.now, test.poll); !got.Equal(test.want) {
			t.Errorf("NextTick(%v, %v) = %v, want %v", test.now, test.poll, got, test.want)
		}
	}
}

// TestFleetWatchWaitsMinPollBetweenPollsWhateverItWasAsked: the library holds
// the floor itself, so no caller — a CLI flag, a zero value, a test's 1 ms —
// samples faster than MinPoll.
func TestFleetWatchWaitsMinPollBetweenPollsWhateverItWasAsked(t *testing.T) {
	t.Parallel()
	for _, requested := range []time.Duration{0, time.Millisecond, 3 * time.Second} {
		seats := newFakeSeats(map[string][]fakeStep{"x": {working("a"), working("a"), gone()}})
		auto := newAutoClock()
		var out bytes.Buffer
		_, err := FleetWatcher{Targets: []string{"x"}, Resolve: seats.resolve, Inspect: seats.inspect, Clock: auto}.
			Watch(context.Background(), WatchOptions{Poll: requested}, &out)
		if err != nil {
			t.Fatalf("Poll %v: Watch() error = %v", requested, err)
		}
		waits := auto.waits()
		if len(waits) != 2 {
			t.Fatalf("Poll %v: armed %v, want two waits between three polls", requested, waits)
		}
		for _, wait := range waits {
			if wait != MinPoll {
				t.Fatalf("Poll %v: armed %v, want every wait %v", requested, waits, MinPoll)
			}
		}
	}
}

// TestTransitionsQuietMonitorWritesOneIdlePerTurnOnly explains the back-to-back
// IDLE lines a --no-working monitor shows: a turn that begins and ends between
// two polls is a new answer, announced as WORKING then IDLE, and the monitor
// drops only the WORKING. A seat that stays at rest on the same answer writes
// nothing more, so two IDLE lines in a row are always two turns.
func TestTransitionsQuietMonitorWritesOneIdlePerTurnOnly(t *testing.T) {
	steps := []fakeStep{idleFor(5, "first"), idleFor(1, "second"), idleFor(2, "second"), gone()}
	// The reader answers each idle turn in order: the first rest, then the turn after it.
	answers := []string{"**Verdict:** one", "**Verdict:** two"}
	for _, testCase := range []struct {
		name      string
		noWorking bool
		want      []string
	}{
		{"the monitor", true, []string{
			`SEEN x idle idle_seconds=5 answer="**Verdict:** one"`,
			`IDLE x idle_seconds=1 answer="**Verdict:** two"`,
			"EXIT x",
		}},
		{"the full stream", false, []string{"SEEN x idle idle_seconds=5", "WORKING x", "IDLE x idle_seconds=1", "EXIT x"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			seats := newFakeSeats(map[string][]fakeStep{"x": steps})
			calls := 0
			lines, _, err := runFleet(t, namedFleet(seats, "x"), WatchOptions{
				Transitions: true, NoWorking: testCase.noWorking,
				Answer: func(context.Context, Chat) (string, error) {
					calls++
					return answers[min(calls, len(answers))-1], nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			assertLines(t, lines, testCase.want)
		})
	}
}

func TestWatchLostNoteRendering(t *testing.T) {
	for _, tc := range []struct{ name, note, suffix string }{
		{"empty", "", ""},
		{"producer", "your last message was not answered — re-send it", ` lost_note="your last message was not answered — re-send it"`},
		{"escaped", "say \"again\"\nIDLE forged\tend", ` lost_note="say \"again\"\nIDLE forged\tend"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, transitions := range []bool{false, true} {
				steps := []fakeStep{idleFor(10, "y")}
				want := []string{"IDLE a idle_seconds=10" + tc.suffix}
				if transitions {
					steps = []fakeStep{working("x"), blocked(), quietFor(20, "x"), idleFor(10, "y"), gone()}
					want = []string{
						"SEEN a working" + tc.suffix,
						"BLOCKED a" + tc.suffix,
						"QUIET a quiet_seconds=20" + tc.suffix,
						"IDLE a idle_seconds=10" + tc.suffix,
						"EXIT a" + tc.suffix,
					}
				}
				for i := range steps {
					steps[i].status.LostNote = tc.note
				}
				seats := newFakeSeats(map[string][]fakeStep{"a": steps})
				lines, _, err := runFleet(t, namedFleet(seats, "a"), WatchOptions{
					Once: !transitions, Transitions: transitions, QuietAfter: 10 * time.Second,
				})
				if err != nil {
					t.Fatal(err)
				}
				assertLines(t, lines, want)
			}
		})
	}
}

func TestWatchStateSourceRendering(t *testing.T) {
	const source = "transcript (Herdr unknown)"
	for _, transitions := range []bool{false, true} {
		steps := []fakeStep{idleFor(10, "y")}
		want := []string{`IDLE a idle_seconds=10 state_source="transcript (Herdr unknown)"`}
		if transitions {
			steps = []fakeStep{working("x"), blocked(), quietFor(20, "x"), idleFor(10, "y"), gone()}
			want = []string{
				`SEEN a working state_source="transcript (Herdr unknown)"`,
				`BLOCKED a state_source="transcript (Herdr unknown)"`,
				`QUIET a quiet_seconds=20 state_source="transcript (Herdr unknown)"`,
				`IDLE a idle_seconds=10 state_source="transcript (Herdr unknown)"`,
				`EXIT a state_source="transcript (Herdr unknown)"`,
			}
		}
		for i := range steps {
			data, err := json.Marshal(steps[i].status)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(data, &fields); err != nil {
				t.Fatal(err)
			}
			fields["state_source"] = source
			data, err = json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &steps[i].status); err != nil {
				t.Fatal(err)
			}
		}
		seats := newFakeSeats(map[string][]fakeStep{"a": steps})
		lines, _, err := runFleet(
			t,
			namedFleet(seats, "a"),
			WatchOptions{Once: !transitions, Transitions: transitions, QuietAfter: 10 * time.Second},
		)
		if err != nil {
			t.Fatal(err)
		}
		assertLines(t, lines, want)
	}
}

// Native rest identity is independent of a transcript's last answer.
func TestWatchNativeRestAndProvenance(t *testing.T) {
	for _, transitions := range []bool{false, true} {
		for _, test := range []struct {
			name            string
			fallback        bool
			sameRest        bool
			newAnswer       bool
			noWorking       bool
			interveningRest bool
		}{
			{name: "adjacent new rest"},
			{name: "new rest after fallback", fallback: true},
			{name: "same rest after fallback", fallback: true, sameRest: true},
			{name: "adjacent new rest and answer", newAnswer: true},
			{name: "consecutive unsettled rests and answer", newAnswer: true, interveningRest: true},
			{name: "new rest and answer after fallback", fallback: true, newAnswer: true},
			{name: "new rest and answer without working", fallback: true, newAnswer: true, noWorking: true},
		} {
			t.Run(fmt.Sprintf("%t/%s", transitions, test.name), func(t *testing.T) {
				first, next := idleFor(10, ""), idleFor(1, "")
				first.status.RestID, next.status.RestID = "terminal:4", "terminal:6"
				if test.sameRest {
					next.status.RestID = first.status.RestID
				}
				if test.newAnswer {
					first.status.Last, next.status.Last = "old", "new"
				}
				steps := []fakeStep{first}
				want := []string{"IDLE a idle_seconds=10"}
				wantIdles := 1
				if transitions {
					want = []string{"SEEN a idle idle_seconds=10"}
					wantIdles = 0
				}
				if test.fallback {
					fallback := idleFor(10, first.status.Last)
					fallback.status.StateSource = "transcript (Herdr unknown)"
					steps = append(steps, fallback, fallback)
				}
				if transitions && test.newAnswer && !test.noWorking {
					want = append(want, "WORKING a")
				}
				if test.interveningRest {
					middle := idleFor(0, first.status.Last)
					middle.status.RestID = "terminal:5"
					steps = append(steps, middle)
				}
				settled := next
				settled.status.IdleSeconds = 10
				steps = append(steps, next, settled, gone())
				if !test.sameRest {
					want = append(want, "IDLE a idle_seconds=10")
					wantIdles++
				}
				want = append(want, "EXIT a")
				if test.noWorking {
					for i, line := range want {
						if strings.HasPrefix(line, "IDLE ") || strings.HasPrefix(line, "SEEN ") {
							want[i] += ` answer="ready"`
						}
					}
				}
				seats := newFakeSeats(map[string][]fakeStep{"a": steps})
				idles := 0
				lines, _, err := runFleet(t, namedFleet(seats, "a"), WatchOptions{
					Transitions: transitions, NoWorking: test.noWorking,
					IdleAfter: 5 * time.Second, Once: transitions && test.sameRest,
					OnIdle: func(Status) error { idles++; return nil },
					Answer: func(context.Context, Chat) (string, error) { return "ready", nil },
				})
				if err != nil || idles != wantIdles {
					t.Fatalf("watch rest idles=%d want=%d err=%v lines=%v", idles, wantIdles, err, lines)
				}
				assertLines(t, lines, want)
			})
		}
	}
	// Claim consumes a blocked snapshot until a genuine WORKING transition.
	// Fallback/recovery alone must not inject a new event token into that stream.
	t.Run("claim ignores provenance", func(t *testing.T) {
		fallback := blocked()
		fallback.status.StateSource = "transcript (Herdr unknown)"
		seats := newFakeSeats(map[string][]fakeStep{
			"a": {blocked(), fallback, fallback, blocked(), working("same answer"), gone()},
		})
		lines, _, err := runFleet(t, namedFleet(seats, "a"), WatchOptions{Transitions: true})
		if err != nil {
			t.Fatal(err)
		}
		assertLines(t, lines, []string{"SEEN a blocked", "WORKING a", "EXIT a"})
	})
}
