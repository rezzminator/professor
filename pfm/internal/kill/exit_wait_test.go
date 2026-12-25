package kill

import (
	"context"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
)

// endingTmux is a chat whose process ends endsAfter the exit line and whose
// pane closes closesAfter it (0 never), told by the finisher's own clock.
type endingTmux struct {
	*fakeTmux
	fakeProc
	step                   *finisherStepClock
	start, exited, killed  time.Time
	endsAfter, closesAfter time.Duration
	reads                  []time.Duration
	// asks and looks count the pane probes and screen reads of the wait itself.
	asks, looks int
}

func (tmux *endingTmux) past(after time.Duration) bool {
	return after > 0 && !tmux.exited.IsZero() && tmux.step.Now().Sub(tmux.exited) >= after
}

func (tmux *endingTmux) Stat(int) (gather.ProcStat, error) {
	if tmux.past(tmux.endsAfter) {
		return gather.ProcStat{}, fs.ErrNotExist
	}
	return gather.ProcStat{StartTime: 7}, nil
}

func (tmux *endingTmux) PaneExists(context.Context, string, string) (bool, error) {
	if !tmux.exited.IsZero() && tmux.killed.IsZero() {
		tmux.asks++
	}
	return !tmux.past(tmux.closesAfter), nil
}

func (tmux *endingTmux) CaptureScreen(context.Context, pfmcall.Target) (string, error) {
	tmux.reads = append(tmux.reads, tmux.step.Now().Sub(tmux.start))
	if !tmux.exited.IsZero() && tmux.killed.IsZero() {
		tmux.looks++
	}
	return idleFrame, nil
}

func (tmux *endingTmux) SendKey(_ context.Context, _ pfmcall.Target, key string) error {
	if key == "Enter" && tmux.exited.IsZero() {
		tmux.exited = tmux.step.Now()
	}
	return nil
}

func (tmux *endingTmux) KillPane(ctx context.Context, socket, pane string) error {
	if tmux.killed.IsZero() {
		tmux.killed = tmux.step.Now()
	}
	return tmux.fakeTmux.KillPane(ctx, socket, pane)
}

// TestTheExitWaitEndsWithTheChatsProcess: both exit waits, the detached
// finisher's and ConfirmExit's, return as the chat's process ends, wait a slow
// one out, and give a pane that never closes no less than its whole poll budget
// before they kill it. The finisher probes the pane no more often than a flat poll
// did, and reads no dialog once the process ended.
func TestTheExitWaitEndsWithTheChatsProcess(t *testing.T) {
	const attempts = 12 // a budget of 11 s between the first and the last look
	for _, row := range []struct {
		name         string
		pid          int
		ends, closes time.Duration
		want         time.Duration
		asks, looks  int
	}{
		{name: "the pane closes with it", pid: 40, ends: 300 * time.Millisecond, closes: 300 * time.Millisecond, want: 375 * time.Millisecond, asks: 1, looks: 1},
		{name: "the pane closes just after it", pid: 40, ends: 300 * time.Millisecond, closes: 390 * time.Millisecond, want: 400 * time.Millisecond, asks: 2, looks: 1},
		{name: "ten seconds to end", pid: 40, ends: 10 * time.Second, closes: 10 * time.Second, want: 10 * time.Second, asks: 10, looks: 10},
		{name: "no process to watch", ends: 300 * time.Millisecond, closes: 300 * time.Millisecond, want: time.Second, asks: 2, looks: 1},
		{name: "never ends", pid: 40, want: 11 * time.Second, asks: 11, looks: 12},
		{name: "ends, its pane never closes", pid: 40, ends: 300 * time.Millisecond, want: 11*time.Second + 1950*time.Millisecond, asks: 18, looks: 12},
	} {
		newTmux := func(jail killJail) (*endingTmux, Dependencies) {
			step := newFinisherStepClock()
			tmux := &endingTmux{
				fakeTmux: &fakeTmux{panePID: row.pid}, step: step, start: step.Now(),
				endsAfter: row.ends, closesAfter: row.closes,
			}
			return tmux, Dependencies{
				Clock: step, Paths: jail.resolved(), ProcFS: tmux, Tmux: tmux, Screen: tmux,
				Spawner: &captureSpawner{}, Refresher: refreshFunc(func(context.Context) error { return nil }),
				Delay: 1500 * time.Millisecond, PollEvery: time.Second, PollAttempts: attempts,
				ConfirmEvery: time.Second,
			}
		}
		t.Run("finisher/"+row.name, func(t *testing.T) {
			jail := newKillJail(t)
			tmux, dependencies := newTmux(jail)
			finisher, err := NewFinisher(jail.open(t), dependencies)
			if err != nil {
				t.Fatal(err)
			}
			err = finisher.Run(context.Background(), ExitArgs{
				Engine: pfmengine.Claude, ID: "77777777-7777-4777-8777-777777777777",
				SocketPath: filepath.Join(jail.tmuxDir, "cc-ends"), SocketName: "cc-ends", PaneID: "%4",
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(tmux.reads) < 2 || tmux.reads[0] != 500*time.Millisecond || tmux.reads[1] != 1500*time.Millisecond ||
				tmux.exited.Sub(tmux.start) < 1500*time.Millisecond {
				t.Fatalf(
					"quiet reads at %v, exit typed at %v; want the second read as the 1.5s delay ends, then the exit",
					tmux.reads,
					tmux.exited.Sub(tmux.start),
				)
			}
			if got := tmux.killed.Sub(tmux.exited); got != row.want {
				t.Fatalf("the exit wait lasted %v, want %v", got, row.want)
			}
			if tmux.asks != row.asks || tmux.looks != row.looks {
				t.Fatalf(
					"%d pane probes and %d dialog reads, want %d and %d",
					tmux.asks,
					tmux.looks,
					row.asks,
					row.looks,
				)
			}
		})
		t.Run("confirm/"+row.name, func(t *testing.T) {
			jail := newKillJail(t)
			tmux, dependencies := newTmux(jail)
			manager, err := New(jail.open(t), dependencies)
			if err != nil {
				t.Fatal(err)
			}
			manager.confirmAttempts = attempts
			tmux.exited = tmux.start
			err = manager.ConfirmExit(context.Background(), Target{
				Engine: pfmengine.Claude, ID: "77777777-7777-4777-8777-777777777777",
				SocketPath: filepath.Join(jail.tmuxDir, "cc-ends"), PaneID: "%4",
			})
			end := tmux.step.Now()
			if row.closes == 0 {
				end = tmux.killed
			}
			if got := end.Sub(tmux.start); got != row.want || (err == nil) != (row.closes > 0) {
				t.Fatalf(
					"ConfirmExit = %v after %v, want an error only for a pane that stays, after %v",
					err,
					got,
					row.want,
				)
			}
		})
	}
}
