package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// countPaneLists counts the painter's pane.list requests: one per sidebar paint.
func countPaneLists(painter *indicatorPainter) *int {
	lists := 0
	call := painter.call
	painter.call = func(ctx context.Context, socket string, lines ...[]byte) ([]json.RawMessage, error) {
		for _, line := range lines {
			if strings.Contains(string(line), `"pane.list"`) {
				lists++
			}
		}
		return call(ctx, socket, lines...)
	}
	return &lists
}

// A settled idle tick scans nothing; a nudge or idleRefresh since the last read re-reads, freshly.
func TestIdleTabBlinkerRereadsTheFleetOnlyWhenNudgedOrDue(t *testing.T) {
	f := newTabStatusFixture()
	painter, stepping := tabPainterFixture(t, f)
	lists := countPaneLists(painter)
	scans := 0
	var fresh []bool
	painter.tabs = func(_ context.Context, _ string, read bool) ([]TabDecoration, error) {
		scans++
		fresh = append(fresh, read)
		return []TabDecoration{tabObservation("idle")}, nil
	}
	const ticks = 124
	var scansAt []int
	stepping.onSleep = func(context.Context) error {
		scansAt = append(scansAt, scans)
		if len(stepping.sleeps) == 3 {
			painter.nudge() // a hook fired while the blinker held the lock
		}
		if len(stepping.sleeps) > ticks {
			return context.Canceled
		}
		return nil
	}
	must(t, painter.run(context.Background()), "run")
	// First sleep is 400 ms (phaseOn), tick k ends at 400+(k-1)*500 ms: nudge read tick 3, refresh tick 123.
	if scans != 3 || *lists != 3 || !slices.Equal(fresh, []bool{true, true, true}) {
		t.Fatalf(
			"scans %d, lists %d, fresh %v over %d ticks; want 3 fresh reads: the first paint, the nudged tick, the due tick",
			scans,
			*lists,
			fresh,
			ticks,
		)
	}
	if scansAt[3] != 2 || scansAt[122] != 2 || scansAt[123] != 3 {
		t.Fatalf("scans before each sleep = %v; want the nudge read at tick 3 and the refresh at tick 123", scansAt)
	}
	if _, err := os.Stat(painter.nudgePath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("nudge after the blinker read it: %v, want it removed", err)
	}
}

// An animated tab advances a frame every tick without a fleet scan per tick.
func TestBlockedTabAnimatesFromTheObservationsAlreadyRead(t *testing.T) {
	f := newTabStatusFixture()
	painter, stepping := tabPainterFixture(t, f)
	scans := 0
	painter.tabs = func(context.Context, string, bool) ([]TabDecoration, error) {
		scans++
		d := tabObservation("blocked")
		d.Glyphs.Blocked = blockedFrames
		return []TabDecoration{d}, nil
	}
	stepping.onSleep = func(context.Context) error {
		if len(stepping.sleeps) > 4 {
			return context.Canceled
		}
		return nil
	}
	must(t, painter.run(context.Background()), "run")
	want := []string{"🔴 Chat", "⭕ Chat", "🔴 Chat", "⭕ Chat", "🔴 Chat"}
	if !slices.Equal(f.renames, want) || scans != 1 {
		t.Fatalf("renames %q, scans %d; want a frame per tick %q from the one scan", f.renames, scans, want)
	}
}

// A blinker whose socket vanished, was retaken or refuses connections stops at that tick without failing.
func TestBlinkerStopsWhenItsHerdrServerIsGone(t *testing.T) {
	// A paint's dial after `herdr session stop` removed the socket, as the tab scan wraps it.
	goneSocketErr := fmt.Errorf("herdr tab status: locate tab views of : list Herdr tab panes: %w",
		Send(context.Background(), filepath.Join(t.TempDir(), "herdr.sock"), []byte("x")))
	for _, tc := range []struct {
		name   string
		owner  func(tick int) (int64, error)
		refuse error
		want   string
		// only says stderr is want alone: the stop is no failure, so no diagnostic is written.
		only bool
		// stop writes the theme off's stop marker ahead of the second tick, whose clear meets refuse.
		stop bool
	}{
		{
			name: "socket removed",
			owner: func(tick int) (int64, error) {
				if tick >= 2 {
					return 0, fmt.Errorf("stat Herdr socket: %w", os.ErrNotExist)
				}
				return 1, nil
			},
			want: "its socket is gone",
		},
		{
			name: "new server on the socket",
			owner: func(tick int) (int64, error) {
				if tick >= 2 {
					return 2, nil
				}
				return 1, nil
			},
			want: "a new Herdr server took its socket",
		},
		{
			name:   "server refuses connections",
			owner:  func(int) (int64, error) { return 1, nil },
			refuse: fmt.Errorf("dial: %w", syscall.ECONNREFUSED),
			want:   "refuses connections",
		},
		{
			name:   "server shutting down",
			owner:  func(int) (int64, error) { return 1, nil },
			refuse: &Refusal{Request: "pane.list", Code: "server_unavailable", Message: "server is shutting down"},
			want:   "herdr indicators: socket /fake/herdr.sock stands down: its Herdr server is shutting down\n",
			only:   true,
		},
		{
			name:   "socket file gone under a paint",
			owner:  func(int) (int64, error) { return 1, nil },
			refuse: goneSocketErr,
			want:   "herdr indicators: socket /fake/herdr.sock stands down: its socket is gone\n",
			only:   true,
		},
		{
			name:   "theme off clears as the server shuts down",
			owner:  func(int) (int64, error) { return 1, nil },
			refuse: &Refusal{Request: "pane.list", Code: "server_unavailable", Message: "server is shutting down"},
			want:   "herdr indicators: socket /fake/herdr.sock stands down: its Herdr server is shutting down\n",
			only:   true,
			stop:   true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := blockedHerdr()
			if tc.refuse != nil {
				server.failList = func(listNo int) error {
					if listNo >= 3 {
						return tc.refuse
					}
					return nil
				}
			}
			painter, stepping, stderr := newTestPainter(t, server, phaseOn)
			painter.cadence.owner = func() (int64, error) { return tc.owner(len(stepping.sleeps)) }
			stepping.onSleep = func(context.Context) error {
				if len(stepping.sleeps) > 10 {
					return context.Canceled
				}
				if tc.stop && len(stepping.sleeps) == 2 {
					must(t, os.WriteFile(painter.stopPath(), nil, 0o600))
				}
				return nil
			}
			if err := painter.run(context.Background()); err != nil {
				t.Fatalf("run = %v, want a clean stop; stderr %q", err, stderr)
			}
			if len(stepping.sleeps) != 2 || server.lists != 3-boolInt(tc.refuse == nil) {
				t.Fatalf("sleeps %d lists %d: want the stop at the second tick", len(stepping.sleeps), server.lists)
			}
			if got := stderr.String(); !strings.Contains(got, tc.want) || tc.only && got != tc.want {
				t.Fatalf("stderr %q lacks %q", stderr, tc.want)
			}
		})
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// A replaced painter leaves tabs to its successor (no owner check, no log); any other restores, naming failures.
func TestCancelledTabPainterHandsItsTabsToASuccessor(t *testing.T) {
	const decorated, restored = "🔴 Chat", "Chat"
	for _, tc := range []struct {
		name string
		// marked is the pid the hand-over mark names, 0 for no mark.
		marked                             int
		themeOff, firstPaint, ownerTimeout bool
		// leftover: a mark of this pid from before the start; paintFails/markerUnreadable: break paint / theme check.
		leftover, paintFails, markerUnreadable bool
		label                                  string
		failed                                 bool
		// log is what the error log must name; "" means it stays empty.
		log string
	}{
		{name: "successor", marked: os.Getpid(), ownerTimeout: true, label: decorated},
		{name: "successor, stopped in the first paint", marked: os.Getpid(), firstPaint: true},
		{name: "stopped for good", label: restored},
		{name: "another painter replaced", marked: os.Getpid() + 1, label: restored},
		{name: "theme off meets the replacement", marked: os.Getpid(), themeOff: true, label: restored},
		{
			name: "stopped for good, owner check out of time", ownerTimeout: true, label: decorated,
			failed: true, log: "tab ownership unproved",
		},
		{name: "a leftover mark names this pid", leftover: true, label: restored},
		{
			name: "marked, a paint fails with no stop", marked: os.Getpid(), paintFails: true,
			failed: true, log: "scan broke",
		},
		{
			name: "marked, the theme check fails", marked: os.Getpid(), markerUnreadable: true,
			label: restored, log: ".stop",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTabStatusFixture()
			painter, stepping := tabPainterFixture(t, f)
			ctx, cancel := context.WithCancel(testwait.Context(t))
			defer cancel()
			if tc.leftover {
				must(t, last2(HandOverIndicators(painter.lockDir, painter.socket, os.Getpid())))
			}
			mark := func() {
				if tc.marked != 0 {
					must(t, last2(HandOverIndicators(painter.lockDir, painter.socket, tc.marked)))
				}
				if tc.themeOff {
					must(t, os.WriteFile(painter.stopPath(), nil, 0o600))
				}
				if tc.markerUnreadable {
					must(t, os.Mkdir(painter.stopPath(), 0o700))
				}
			}
			stop := func() {
				mark()
				cancel()
			}
			painter.tabs = func(context.Context, string, bool) ([]TabDecoration, error) {
				if tc.paintFails {
					mark()
					return nil, errors.New("scan broke")
				}
				if tc.firstPaint {
					stop()
					return nil, fmt.Errorf("scan the fleet: %w", ctx.Err())
				}
				d := tabObservation("blocked")
				d.Validate = func(context.Context) (bool, error) {
					if ctx.Err() != nil && tc.ownerTimeout {
						return false, context.DeadlineExceeded
					}
					return true, nil
				}
				return []TabDecoration{d}, nil
			}
			stepping.onSleep = func(sleepCtx context.Context) error {
				stop()
				return sleepCtx.Err()
			}
			err := painter.run(ctx)
			if (err != nil) != tc.failed || tc.ownerTimeout && tc.failed && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("run = %v, want a failure: %v", err, tc.failed)
			}
			if !tc.firstPaint && !tc.paintFails && f.label != tc.label {
				t.Fatalf("label = %q, want %q", f.label, tc.label)
			}
			path := filepath.Join(painter.lockDir, "indicators"+ErrorLogSuffix)
			log, readErr := os.ReadFile(path)
			if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
				t.Fatal(readErr)
			}
			if tc.log == "" && len(log) != 0 || !strings.Contains(string(log), tc.log) {
				t.Fatalf("%s = %q, want it to name %q (empty: nothing logged)", path, log, tc.log)
			}
		})
	}
}

// A signal's restore is bounded: a hanging owner check is given up at the budget and named.
func TestCancelledTabPainterRestoresWithinItsBudget(t *testing.T) {
	f := newTabStatusFixture()
	painter, stepping := tabPainterFixture(t, f)
	budget := clock.NewFake(phaseOn)
	stepping.Clock = budget
	ctx, cancel := context.WithCancel(testwait.Context(t))
	defer cancel()
	restoring := make(chan struct{})
	painter.tabs = func(context.Context, string, bool) ([]TabDecoration, error) {
		d := tabObservation("blocked")
		d.Validate = func(validateCtx context.Context) (bool, error) {
			if ctx.Err() == nil {
				return true, nil
			}
			close(restoring)
			<-validateCtx.Done() // the restore's owner check hangs until its budget ends
			return false, validateCtx.Err()
		}
		return []TabDecoration{d}, nil
	}
	stepping.onSleep = func(sleepCtx context.Context) error {
		cancel()
		return sleepCtx.Err()
	}
	done := make(chan error, 1)
	go func() { done <- painter.run(ctx) }()
	testwait.Receive(t, "the cancelled painter's restore to hang on its owner check", restoring)
	select {
	case err := <-done:
		t.Fatalf("run = %v before its restore budget ran out", err)
	default:
	}
	budget.Advance(restoreBudget)
	err, _ := testwait.Receive(t, "the cancelled painter's restore gave up at its budget", done)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("run = %v, want the restore given up at its budget", err)
	}
}

// A probe's change (failed turn, dead engine) re-reads; a failing probe reads as change, named once.
func TestIdleTabBlinkerRereadsWhenItsProbeSeesAChange(t *testing.T) {
	f := newTabStatusFixture()
	painter, stepping := tabPainterFixture(t, f)
	stderr := &strings.Builder{}
	painter.stderr = stderr
	scans, probes, validates := 0, 0, 0
	var fresh []bool
	painter.tabs = func(_ context.Context, _ string, read bool) ([]TabDecoration, error) {
		scans++
		fresh = append(fresh, read)
		d := tabObservation("idle")
		d.Validate = func(context.Context) (bool, error) { validates++; return true, nil }
		if scans >= 3 {
			d.Name = "Renamed"
		}
		return []TabDecoration{d}, nil
	}
	painter.tabsChanged = func(context.Context, string) (bool, error) {
		probes++
		switch len(stepping.sleeps) {
		case 4:
			return true, nil
		case 6, 7:
			return false, errors.New("pane.list refused")
		}
		return false, nil
	}
	const ticks = 9
	var scansAt []int
	stepping.onSleep = func(context.Context) error {
		scansAt = append(scansAt, scans)
		if len(stepping.sleeps) > ticks {
			return context.Canceled
		}
		return nil
	}
	must(t, painter.run(context.Background()), "run")
	// scansAt[k] is the count before sleep k+1, so after tick k.
	if want := []int{1, 1, 1, 1, 2, 2, 3, 4, 4, 4}; !slices.Equal(scansAt, want) {
		t.Fatalf(
			"scans after each tick = %v, want %v: a re-read at the changed tick and each failed probe",
			scansAt,
			want,
		)
	}
	// Only the first paint reads fresh: a probed change, or a probe that could not tell, lets the provider reuse.
	if want := []bool{true, false, false, false}; !slices.Equal(fresh, want) {
		t.Fatalf("fresh per read = %v, want %v", fresh, want)
	}
	// A read that is not fresh reconciles only a tab whose observation changed: the renamed one at the third read.
	if validates != 2 || !slices.Equal(f.renames, []string{"⚪ Chat", "⚪ Renamed"}) {
		t.Fatalf("validates %d, renames %q; want 2: the fresh read and the changed observation", validates, f.renames)
	}
	eq(t, probes, ticks, "probes, ticks, want one per tick")
	if got := strings.Count(stderr.String(), "probe the tabs of socket"); got != 1 ||
		!strings.Contains(stderr.String(), "pane.list refused") {
		t.Fatalf("stderr %q: want the failing probe named once with its cause", stderr)
	}
}

// Every frame plays on reused reads: own reports bump the revision, so a write gated on the scan's would stall.
func TestTabPainterAnimatesBlockedWhileItsPaneRevisionMoves(t *testing.T) {
	f := newTabStatusFixture()
	painter, stepping := tabPainterFixture(t, f)
	painter.tabs = func(context.Context, string, bool) ([]TabDecoration, error) {
		d := tabObservation("blocked")
		d.Glyphs.Blocked = blockedFrames
		return []TabDecoration{d}, nil
	}
	stepping.onSleep = func(context.Context) error {
		if len(stepping.sleeps) > 4 {
			return context.Canceled
		}
		f.revision++ // a sidebar report between the ticks
		return nil
	}
	must(t, painter.run(context.Background()), "run")
	want := []string{"🔴 Chat", "⭕ Chat", "🔴 Chat", "⭕ Chat", "🔴 Chat"}
	eqSlice(t, f.renames, want, "renames")
}
