package herdr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// A tab painter that finds the blinker lock held leaves the nudge and does no work of its own.
func TestHookFiredPainterNudgesTheRunningBlinker(t *testing.T) {
	painter, _, _ := newTestPainter(t, &fakeIndicatorHerdr{}, phaseOn)
	painter.tabs = func(context.Context, string, bool) ([]TabDecoration, error) {
		t.Fatal("a painter that lost the lock scanned the fleet")
		return nil, nil
	}
	release, held, err := painter.takeBlinkerLock()
	if err != nil || !held {
		t.Fatalf("take lock: %t %v", held, err)
	}
	defer release()
	must(t, painter.run(context.Background()))
	if _, err := os.Stat(painter.nudgePath()); err != nil {
		t.Fatalf("nudge = %v, want it left for the blinker", err)
	}
}

// A nudge left as the blinker stopped is taken (lock retaken, tab painted); one it cannot take never spins.
func TestStoppingBlinkerTakesTheNudgeLeftAsItStopped(t *testing.T) {
	observation := tabObservation("idle")
	observation.AgentStatus = "idle"
	idle := []TabDecoration{observation}
	for _, tc := range []struct {
		name  string
		reads [][]TabDecoration // the tab reads in order; an empty read is the one a hook nudged
		stuck bool              // the nudge path is a directory no Remove takes
		label string
	}{
		{"stops after its first paint", [][]TabDecoration{nil, idle}, false, "⚪ Chat"},
		{"stops at a tick", [][]TabDecoration{idle, nil, idle}, false, "⚪ Chat"},
		{"a nudge it cannot take", [][]TabDecoration{nil}, true, "Chat"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTabStatusFixture()
			f.state = "idle"
			painter, stepping := tabPainterFixture(t, f)
			painter.cadence.idleRefresh = time.Nanosecond // every tick re-reads the tabs
			if tc.stuck {
				must(t, os.MkdirAll(filepath.Join(painter.nudgePath(), "held"), 0o700))
			}
			reads := 0
			painter.tabs = func(context.Context, string, bool) ([]TabDecoration, error) {
				if reads == len(tc.reads) {
					t.Fatalf("tab read %d, want %d", reads+1, len(tc.reads))
				}
				read := tc.reads[reads]
				reads++
				if len(read) == 0 {
					f.label = "Chat" // the born chat's tab, bare
					painter.nudge()  // its hook found the lock held
				}
				return slices.Clone(read), nil
			}
			stepping.onSleep = func(context.Context) error {
				if reads == len(tc.reads) {
					return context.Canceled
				}
				return nil
			}
			must(t, painter.run(context.Background()), "run")
			if reads != len(tc.reads) || f.label != tc.label {
				t.Fatalf("tab reads %d, label %q; want %d reads and the label %q",
					reads, f.label, len(tc.reads), tc.label)
			}
			if _, err := os.Stat(painter.nudgePath()); !tc.stuck && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("nudge %s after the repaint: %v, want it taken", painter.nudgePath(), err)
			}
		})
	}
}

// A rename's nudge lands under the socket's key; no lock directory means nothing to nudge.
func TestNudgeIndicatorsLeavesTheSocketsNudge(t *testing.T) {
	home := got((paths.OSEnv{}).Home())(t)
	lockDir := paths.HerdrLockDir(home)
	must(t, os.RemoveAll(lockDir))
	socket := filepath.Join(t.TempDir(), "herdr.sock")
	nudge := filepath.Join(lockDir, "indicators-"+socketKey(socket)+".nudge")
	if err := NudgeIndicators(socket); err != nil {
		t.Fatalf("nudge with no lock directory = %v, want nil", err)
	}
	if _, err := os.Stat(lockDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lock directory after a nudge nothing reads: %v, want it absent", err)
	}
	must(t, os.MkdirAll(lockDir, 0o700))
	must(t, NudgeIndicators(socket))
	if _, err := os.Stat(nudge); err != nil {
		t.Fatalf("nudge %s = %v, want it left for the blinker", nudge, err)
	}
}
