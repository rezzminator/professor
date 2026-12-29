package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// Theme off wins: its stop marker, however early, is left alone; only theme on removes it.
func TestARunThatBeganBeforeThemeOffLeavesTheStopMarker(t *testing.T) {
	server := blockedHerdr()
	painter, _, stderr := newTestPainter(t, server, phaseOn)
	// Theme off, between the run's start and its record.
	must(t, painter.writeStop(context.Background()))
	if err := painter.record(context.Background()); !errors.Is(err, errThemeOff) {
		t.Fatalf("record = %v, want errThemeOff", err)
	}
	must(t, last2(os.Stat(painter.stopPath())), "the theme off's stop marker was removed")
	if _, err := os.Stat(painter.recordPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a run that stood down recorded its socket: %v", err)
	}
	if len(server.writes) != 0 || stderr.Len() != 0 {
		t.Fatalf("writes %v, stderr %q, want none", server.writes, stderr)
	}

	// A theme off ending between start and record wins too: no record re-created, no paint while unlinking.
	finished := blockedHerdr()
	earlier, _, _ := newTestPainter(t, finished, phaseOn)
	must(t, earlier.record(context.Background()))
	late, _, _ := newTestPainter(t, finished, phaseOn)
	late.lockDir = earlier.lockDir
	must(t, clearRecordedIndicators(
		context.Background(), earlier.lockDir, io.Discard, finished.call, allowPaneProof,
	), "theme off")
	if err := late.record(context.Background()); !errors.Is(err, errThemeOff) {
		t.Fatalf("record after a finished theme off = %v, want errThemeOff", err)
	}
	if _, err := os.Stat(late.recordPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a run that began before a finished theme off re-created the record: %v", err)
	}
	// ... until the theme on retires the marker: the next run records again.
	must(t, RetireIndicatorStops(earlier.lockDir), "theme on")
	next, _, _ := newTestPainter(t, finished, phaseOn)
	next.lockDir = earlier.lockDir
	must(t, next.record(context.Background()), "record of the next theme-on run")
	if _, err := os.Stat(next.stopPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the theme on kept the theme off's marker: %v", err)
	}
}

// A theme off starting mid-write waits on the shared stop lock, then clears what was written.
func TestThemeOffAfterAPaintReadsNoMarkerStillClearsItsWrite(t *testing.T) {
	// The stop lock polls the process clock: a parked poll is the theme off waiting.
	polls := clock.NewFake(time.Now().Add(testwait.HungLimit))
	testwait.ProcessClock(t, polls)
	server := blockedHerdr()
	painter, _, _ := newTestPainter(t, server, phaseOn)
	must(t, painter.record(context.Background()))
	var serverMu sync.Mutex
	serve := func(ctx context.Context, socket string, lines ...[]byte) ([]json.RawMessage, error) {
		serverMu.Lock()
		defer serverMu.Unlock()
		return server.call(ctx, socket, lines...)
	}
	themeOff := make(chan error, 1)
	started := false
	painter.call = func(ctx context.Context, socket string, lines ...[]byte) ([]json.RawMessage, error) {
		if !started && strings.Contains(string(lines[0]), "report_metadata") {
			started = true
			go func() {
				themeOff <- clearRecordedIndicators(context.Background(), painter.lockDir, io.Discard, serve, allowPaneProof)
			}()
			// The theme off must be parked on this write's stop lock, or it wrote its marker past it.
			marked := false
			testwait.Until(t, "the theme off to wait on the paint's stop lock", func() (bool, string) {
				if _, err := os.Stat(painter.stopPath()); err == nil {
					marked = true
					return true, "the stop marker is written"
				}
				return polls.Pending() > 0, polls.String()
			})
			if marked {
				t.Fatal("the theme off wrote its stop marker while the paint held the stop lock")
			}
		}
		return serve(ctx, socket, lines...)
	}
	must(t, last3(painter.paint(context.Background())), "paint")
	if !started {
		t.Fatal("the paint sent no report_metadata write")
	}
	// The paint released the stop lock: the theme off's next poll takes it.
	polls.Advance(time.Minute)
	if err, _ := testwait.Receive(t, "the theme off to end after the paint's write", themeOff); err != nil {
		t.Fatalf("theme off = %v", err)
	}
	if len(server.panes[0].Tokens) != 0 || len(server.spaces[0].Tokens) != 0 {
		t.Fatalf("tokens after theme off: pane %v, workspace %v, want none",
			server.panes[0].Tokens, server.spaces[0].Tokens)
	}
	if _, err := os.Stat(painter.recordPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the theme off left the socket's record: %v", err)
	}
}

// A stop marker or lost record before a write (tokens, then tab labels) sends nothing and ends clean.
func TestAPaintAfterThemeOffWritesNothing(t *testing.T) {
	for _, tc := range []struct {
		name string
		off  func(*indicatorPainter) error
	}{
		{"the stop marker", func(p *indicatorPainter) error { return p.writeStop(context.Background()) }},
		{"the removed record", func(p *indicatorPainter) error { return os.Remove(p.recordPath()) }},
	} {
		for _, duringTabs := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, during the tab paint %v", tc.name, duringTabs), func(t *testing.T) {
				server := blockedHerdr()
				painter, _, _ := newTestPainter(t, server, phaseOn)
				must(t, painter.record(context.Background()))
				painter.tabs = func(context.Context, string, bool) ([]TabDecoration, error) {
					if duringTabs {
						if err := tc.off(painter); err != nil {
							return nil, err
						}
					}
					return []TabDecoration{tabObservation("blocked")}, nil
				}
				tab, serve := newTabStatusFixture(), painter.call
				painter.call = func(ctx context.Context, socket string, lines ...[]byte) ([]json.RawMessage, error) {
					line := string(lines[0])
					if strings.Contains(line, `"tab.`) || strings.Contains(line, `"pane.get"`) {
						return tab.call(ctx, socket, lines...)
					}
					return serve(ctx, socket, lines...)
				}
				if !duringTabs {
					must(t, tc.off(painter))
				}
				blocked, wrote, err := painter.paint(context.Background())
				if err != nil || len(tab.renames) != 0 || !blocked {
					t.Fatalf("paint = blocked %v err %v, tab renames %q; want no rename and no error",
						blocked, err, tab.renames)
				}
				if !duringTabs && (wrote || len(server.writes) != 0) {
					t.Fatalf("paint wrote %v, writes %v; want no write", wrote, server.writes)
				}
			})
		}
	}
}

// A painter started after a finished theme off leaves the marker and paints nothing; theme on removes it.
func TestAPainterStartedAfterThemeOffLeavesTheMarker(t *testing.T) {
	server := blockedHerdr()
	painter, _, _ := newTestPainter(t, server, phaseOn)
	must(t, painter.record(context.Background()))
	must(t, clearRecordedIndicators(
		context.Background(), painter.lockDir, io.Discard, server.call, allowPaneProof,
	), "theme off")
	writes := len(server.writes)
	late, stepping, stderr := newTestPainter(t, server, phaseOn)
	late.lockDir = painter.lockDir
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stepping.onSleep = func(ctx context.Context) error {
		cancel() // a painter that went on to blink ends here
		return ctx.Err()
	}
	must(t, late.run(ctx), "run after theme off", stderr)
	must(t, last2(os.Stat(late.stopPath())), "a painter started after theme off removed the stop marker")
	if _, err := os.Stat(late.recordPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a painter started after theme off recorded its socket: %v", err)
	}
	if got := server.writes[writes:]; len(got) != 0 {
		t.Fatalf("a painter started after theme off painted %v", got)
	}
}

// A FIFO or directory at the stop marker or lock is a named error, never a hang.
func TestStopPathsRefuseAFIFOOrADirectory(t *testing.T) {
	for _, tc := range []struct {
		name, what string
		path       func(*indicatorPainter) string
		make       func(string) error
	}{
		{"a FIFO at the stop marker", "herdr indicators: {dir}/indicators-3e7c66b7.stop: indicator stop marker is not a regular file", (*indicatorPainter).stopPath, fifo},
		{"a directory at the stop marker", "herdr indicators: {dir}/indicators-3e7c66b7.stop: indicator stop marker is not a regular file", (*indicatorPainter).stopPath, directory},
		{"a FIFO at the stop lock", "indicator stop lock is not a regular file", (*indicatorPainter).stopLockPath, fifo},
		{"a directory at the stop lock", "open indicator stop lock: is a directory", (*indicatorPainter).stopLockPath, directory},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := blockedHerdr()
			painter, _, _ := newTestPainter(t, server, phaseOn)
			must(t, os.MkdirAll(painter.lockDir, 0o700))
			must(t, tc.make(tc.path(painter)))
			done := make(chan error, 1)
			go func() { done <- painter.run(context.Background()) }()
			err, _ := testwait.Receive(t, "run refused "+tc.name, done)
			if got := strings.ReplaceAll(fmt.Sprint(err), painter.lockDir, "{dir}"); got != tc.what {
				t.Fatalf("run = %q, want %q", got, tc.what)
			}
			if len(server.writes) != 0 {
				t.Fatalf("a run refused at its %s painted %v", tc.what, server.writes)
			}
		})
	}
}

func fifo(path string) error      { return syscall.Mkfifo(path, 0o600) }
func directory(path string) error { return os.Mkdir(path, 0o700) }
