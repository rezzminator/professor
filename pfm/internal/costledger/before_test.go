package costledger

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

// at reads a stamp, or a clock time of 2026-10-09.
func at(text string) time.Time {
	if len(text) < 20 {
		text = "2026-10-09T" + text + "Z"
	}
	parsed, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		panic(err)
	}
	return parsed
}

// costRow is a ledger row logged at a clock time of 2026-10-09.
func costRow(clock string, cost int64) Row {
	ts := ""
	if clock != "" {
		ts = "2026-10-09T" + clock + "Z"
	}
	return Row{RequestID: clock, TS: ts, SessionID: sessionA, CostUSDMicros: micros(cost), Join: JoinLogSpan}
}

func state(usd float64, atClock, until string) CostState {
	s := CostState{USD: usd}
	if atClock != "" {
		s.At = at(atClock)
	}
	if until != "" {
		s.Until = at(until)
	}
	return s
}

// The before-ledger amount is read from the transcript's cost-state lines, never guessed from a live
// total: a cost-state is the exact running total at one exit, so the rows of the launches up to it
// (every row before the next launch's first line), taken from it, leave what the ledger never saw.
func TestBeforeLedgerIsWhatTheCostStatesHoldBeyondTheRowsUpToTheirExit(t *testing.T) {
	type rows = []Row
	type states = []CostState
	for _, tc := range []struct {
		name   string
		rows   rows
		states states
		want   int64
	}{
		{"no cost-state: nothing is known to precede the ledger", rows{costRow("18:00:00.000", 5_000_000)}, nil, 0},
		{
			"a session first seen by the ledger after its exit",
			rows{costRow("20:51:17.218", 1_440_000)},
			states{state(75.2011, "20:51:03.408", "20:51:10.000")},
			75_201_100,
		},
		{
			"a healthy resume: the launch before was fully ledgered",
			rows{costRow("18:00:00.000", 17_580), costRow("18:05:00.000", 18_190)},
			states{state(0.0175803, "18:00:30.000", "18:04:00.000")},
			0,
		},
		{
			"a launch that ran with no sink, between two that logged",
			rows{costRow("17:00:00.000", 10_000_000), costRow("19:00:00.000", 3_000_000)},
			states{state(10, "17:30:00.000", "18:00:00.000"), state(15, "18:30:00.000", "18:59:00.000")},
			5_000_000,
		},
		{
			"a reload: the last call's row trails its line, the next launch began within the grace",
			rows{costRow("18:00:00.250", 2_000_000)},
			states{state(2, "18:00:00.000", "18:00:01.000")},
			0,
		},
		{
			"a row of the next launch, later than the grace, is not part of the earlier exit",
			rows{costRow("18:00:05.000", 2_000_000)},
			states{state(2, "18:00:00.000", "18:00:03.000")},
			2_000_000,
		},
		{
			"a background agent's rows after the main thread's last line belong to the launch they ran in",
			rows{costRow("18:00:00.000", 1_000_000), costRow("18:04:00.000", 1_000_000)},
			states{state(2, "18:00:00.100", "18:10:00.000")},
			0,
		},
		{
			"a closed chat: every row precedes its last exit",
			rows{costRow("18:04:00.000", 2_000_000)},
			states{state(2, "18:00:00.000", "")},
			0,
		},
		{
			"a crash after the ledger began, then a resume to the earlier total: the earlier cost-state still names it",
			rows{costRow("11:30:00.000", 5_000_000), costRow("12:10:00.000", 3_000_000)},
			states{state(75, "10:00:00.000", "11:00:00.000"), state(78, "12:30:00.000", "")},
			75_000_000,
		},
		{
			"a ledger above the cost-state leaves no negative before",
			rows{costRow("18:00:00.000", 9_000_000)},
			states{state(5, "18:30:00.000", "")},
			0,
		},
		{
			"a cost-state with no exit time is bounded by the next launch's first line",
			rows{costRow("18:00:00.000", 1_000_000)},
			states{state(4, "", "17:00:00.000")},
			4_000_000,
		},
		{
			"a row whose cost never arrived counts nothing, a row with no time counts as logged",
			rows{
				{RequestID: "a", TS: "2026-10-09T18:00:00.000Z", SessionID: sessionA, Join: JoinSpan},
				costRow("", 1_000_000),
			},
			states{state(3, "18:30:00.000", "")},
			2_000_000,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := BeforeLedger(tc.rows, tc.states); got != tc.want {
				t.Fatalf("BeforeLedger = %d micro-dollars, want %d", got, tc.want)
			}
		})
	}
}

func wantStates(t *testing.T, got, want []CostState) {
	t.Helper()
	same := func(a, b CostState) bool { return a.USD == b.USD && a.At.Equal(b.At) && a.Until.Equal(b.Until) }
	if !slices.EqualFunc(got, want, same) {
		t.Fatalf("States = %+v, want %+v", got, want)
	}
}

// A cost-state is placed at the last stamp before it and bounded by the first stamp after it, and the
// transcript is closed only while no stamp follows its last one.
func TestAnchorsPlaceEachCostStateAtTheLastStampBeforeIt(t *testing.T) {
	var anchors Anchors
	if anchors.Closed() || len(anchors.States()) != 0 {
		t.Fatalf("a collector that saw nothing holds %v closed=%v", anchors.States(), anchors.Closed())
	}
	anchors.Stamp("2026-10-09T18:00:00.000Z")
	anchors.Stamp("2026-10-09T18:22:32.744Z")
	anchors.State(11.8434, 0, 0)
	anchors.State(11.8434, 0, 0)
	if !anchors.Closed() {
		t.Fatal("no stamp follows the last cost-state, want closed")
	}
	anchors.Stamp("2026-10-09T20:50:58.724Z")
	anchors.State(75.2011, 1791567826254, 11232465)
	anchors.Stamp("2026-10-09T21:00:00.000Z")
	if anchors.Closed() {
		t.Fatal("a stamp follows the last cost-state, want open")
	}
	wantStates(t, anchors.States(), []CostState{
		state(11.8434, "18:22:32.744", "20:50:58.724"),
		state(11.8434, "18:22:32.744", "20:50:58.724"),
		state(75.2011, "20:50:58.724", "21:00:00.000"),
	})
}

func TestAnchorsPlaceAStateWithNoStampBeforeItAtTheZeroTime(t *testing.T) {
	var anchors Anchors
	anchors.State(1, 0, 0)
	anchors.Stamp("not a time")
	anchors.State(2, 0, 0)
	got := anchors.States()
	if len(got) != 2 || !got[0].At.IsZero() || !got[1].At.IsZero() {
		t.Fatalf("States = %+v, want both cost-states at the zero time", got)
	}
}

// The exit is the later of the last stamp before the cost-state and startTime + totalDuration: a main
// thread that went quiet while background agents worked stamps nothing.
func TestAnchorsTakeTheExitFromTheClockFieldsWhenTheStampsAreOlder(t *testing.T) {
	var anchors Anchors
	anchors.Stamp("2026-10-09T18:22:30.047Z")
	anchors.State(11.8434, 1791567826254, 2326475) // 18:22:32.729, 2.7 s past the last stamp
	anchors.Stamp("2026-10-09T19:00:00.000Z")
	anchors.State(12, 1791567826254, 1000) // 17:43:47.254: older than the stamp, the stamp stands
	got := anchors.States()
	if len(got) != 2 || !got[0].At.Equal(at("18:22:32.729")) || !got[1].At.Equal(at("19:00:00.000")) {
		t.Fatalf("States = %v, want exits 18:22:32.729Z and 19:00:00.000Z", got)
	}
}

// A checkpoint whose open index names no state is a damaged bookmark, not a damaged anchor set: the
// states are kept, and the next stamp closes only the state still open.
func TestAnchorsKeepTheStatesOfACheckpointWithADamagedOpenIndex(t *testing.T) {
	var anchors Anchors
	raw := `{"states":[{"USD":1,"At":"2026-10-09T18:00:00Z","Until":"2026-10-09T19:00:00Z"},` +
		`{"USD":2,"At":"2026-10-09T20:00:00Z","Until":"0001-01-01T00:00:00Z"}],"stamp":"","stamped":false,"open":9}`
	if err := json.Unmarshal([]byte(raw), &anchors); err != nil {
		t.Fatalf("decode checkpoint: %v", err)
	}
	anchors.Stamp("2026-10-09T21:00:00Z")
	wantStates(t, anchors.States(), []CostState{state(1, "18:00:00", "19:00:00"), state(2, "20:00:00", "21:00:00")})
}
