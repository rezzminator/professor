package reload

import (
	"context"
	"io"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
)

// endingTmux is a chat busy for its first busyFor, that swallows its first
// swallows Enters and whose process ends endsAfter the /exit it took.
type endingTmux struct {
	fakeReloadTmux
	paneStays          bool // the pane is never listed dead
	clock              *clock.Fake
	busyFor, endsAfter time.Duration
	swallows           int
	enters             []time.Duration
	exited, respawned  time.Time
	firstRead          time.Duration
	captures           int
	deadCaptures       int // of those, the ones after the process ended
	fakeReloadProc
}

func (tmux *endingTmux) at() time.Duration { return tmux.clock.Now().Sub(time.Unix(0, 0)) }

func (tmux *endingTmux) ended() bool {
	return !tmux.exited.IsZero() && tmux.clock.Now().Sub(tmux.exited) >= tmux.endsAfter
}

func (tmux *endingTmux) Stat(int) (gather.ProcStat, error) {
	if tmux.ended() {
		return gather.ProcStat{}, fs.ErrNotExist
	}
	return gather.ProcStat{StartTime: 7}, nil
}

func (tmux *endingTmux) ListPanes(context.Context, string) ([]Pane, error) {
	return []Pane{{ID: "%7", Dead: !tmux.paneStays && tmux.ended() && tmux.respawn == "", PID: 700}}, nil
}

func (tmux *endingTmux) CaptureScreen(ctx context.Context, target pfmcall.Target) (string, error) {
	tmux.captures++
	if tmux.captures == 1 {
		tmux.firstRead = tmux.at()
	}
	if tmux.ended() {
		tmux.deadCaptures++
	}
	if tmux.at() < tmux.busyFor {
		return "Claude\n✻ Thinking… (12s · ↓ 1.2k tokens · esc to interrupt)\n❯ ", nil
	}
	return tmux.fakeReloadTmux.CaptureScreen(ctx, target)
}

func (tmux *endingTmux) SendKey(_ context.Context, _ pfmcall.Target, key string) error {
	if key != "Enter" || tmux.literal != "/exit" {
		return nil
	}
	tmux.enters = append(tmux.enters, tmux.at())
	if len(tmux.enters) > tmux.swallows {
		tmux.exited, tmux.literal = tmux.clock.Now(), ""
	}
	return nil
}

func (tmux *endingTmux) Respawn(ctx context.Context, socket, pane, cwd, command string) error {
	tmux.respawned = tmux.clock.Now()
	return tmux.fakeReloadTmux.Respawn(ctx, socket, pane, cwd, command)
}

// TestRunRespawnsAsTheChatsProcessEnds: /exit goes in no sooner than the
// lead-in and two quiet reads a poll apart, and the respawn follows the end of
// the chat's process, a slow one and one whose first Enters were lost included.
func TestRunRespawnsAsTheChatsProcessEnds(t *testing.T) {
	const ms = time.Millisecond
	for _, row := range []struct {
		name          string
		busyFor, ends time.Duration
		swallows      int
		enters        []time.Duration
		respawnAfter  time.Duration
	}{
		{name: "quiet at once", ends: 300 * ms, enters: []time.Duration{1500 * ms}, respawnAfter: 375 * ms},
		{name: "the calling turn runs on", busyFor: time.Second, ends: 300 * ms, enters: []time.Duration{2500 * ms}, respawnAfter: 375 * ms},
		{name: "ten seconds to end", ends: 10 * time.Second, enters: []time.Duration{1500 * ms}, respawnAfter: 10 * time.Second},
		{name: "the first two Enters are lost", swallows: 2, ends: 300 * ms, enters: []time.Duration{1500 * ms, 1500 * ms, 2500 * ms}, respawnAfter: 400 * ms},
	} {
		t.Run(row.name, func(t *testing.T) {
			fake := clock.NewFake(time.Unix(0, 0))
			tmux := &endingTmux{clock: fake, busyFor: row.busyFor, endsAfter: row.ends, swallows: row.swallows}
			_, err := runOnFake(t, context.Background(), reloadIdleWaitRequest("/tmp/tmux-1000/probe-reload-ends"),
				Options{SIDDir: t.TempDir(), ExitTries: 3, Clock: fake}, tmux, tmux, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			if tmux.firstRead != 500*ms || !slices.Equal(tmux.enters, row.enters) {
				t.Fatalf("first read at %v, Enter at %v; want 500ms, %v", tmux.firstRead, tmux.enters, row.enters)
			}
			if got := tmux.respawned.Sub(tmux.exited); got != row.respawnAfter {
				t.Fatalf("respawned %v after the /exit was taken, want %v", got, row.respawnAfter)
			}
		})
	}
}

// TestRunKeepsItsWholeBudgetForAPaneThatStays: the short checks after the
// chat's process ended spend no try and read no screen, so a pane that never
// reads dead is given up on no sooner than by polls a full second apart.
func TestRunKeepsItsWholeBudgetForAPaneThatStays(t *testing.T) {
	fake := clock.NewFake(time.Unix(0, 0))
	tmux := &endingTmux{clock: fake, endsAfter: 300 * time.Millisecond, paneStays: true}
	_, err := runOnFake(t, context.Background(), reloadIdleWaitRequest("/tmp/tmux-1000/probe-reload-stays"),
		Options{SIDDir: t.TempDir(), ExitTries: 3, ExitGraceTries: 2, Clock: fake}, tmux, tmux, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "/exit did not complete after 5 polls") || tmux.respawn != "" {
		t.Fatalf("Run = %v, respawn %q; want it given up after 5 polls", err, tmux.respawn)
	}
	if got, want := fake.Now().Sub(tmux.exited), 5*time.Second+1950*time.Millisecond; got != want {
		t.Fatalf("given up %v after the /exit, want %v: 5 polls a second apart past the short ones", got, want)
	}
	if tmux.deadCaptures != 5 {
		t.Fatalf("%d screen reads after the process ended, want 5", tmux.deadCaptures)
	}
}

// TestRunHerdrJudgesTheCallingTurnOnlyOnceItsLeadInIsOver: a prompt or a typed
// line still on the pane inside the lead-in is the calling turn's own and is
// neither refused nor stashed; the same thing after it is.
func TestRunHerdrJudgesTheCallingTurnOnlyOnceItsLeadInIsOver(t *testing.T) {
	const settled = 1500 * time.Millisecond
	for _, row := range []struct {
		name, mode, text string
		until            time.Duration
		stashes          bool
		want             string
	}{
		{name: "blocked inside the lead-in", mode: "blocked", text: "❯ ", until: settled},
		{name: "blocked after it", mode: "blocked", text: "❯ ", until: time.Hour, want: "native reload target is blocked"},
		{name: "typed line inside the lead-in", text: "❯ /pfm:reload", until: settled},
		{name: "draft after it", text: "❯ parked draft", until: time.Hour, stashes: true},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newReloadHerdrFixture(t)
			fake := clock.NewFake(time.Unix(0, 0))
			f.options.Clock, f.options.Delay, f.options.Poll = fake, settled, time.Second
			f.mode, f.text = row.mode, row.text
			var settle func()
			settle = func() {
				if fake.Now().Sub(time.Unix(0, 0)) < row.until {
					f.onRead = settle
					return
				}
				f.mode, f.text = "", "❯ "
			}
			f.onRead = settle
			var stderr strings.Builder
			_, err := runHerdrOnFake(t, context.Background(), f.request, f.options, &stderr)
			if row.want != "" {
				if err == nil || err.Error() != row.want || len(f.typed) != 0 {
					t.Fatalf("RunHerdr error=%v typed=%q, want %q and nothing typed", err, f.typed, row.want)
				}
				return
			}
			if stashed := slices.Contains(f.keys, "ctrl+s"); stashed != row.stashes {
				t.Fatalf("keys=%q, want stashed=%v (error %v)", f.keys, row.stashes, err)
			}
			if !row.stashes && (err != nil || !slices.Equal(f.typed, []string{"/exit"})) {
				t.Fatalf("RunHerdr error=%v typed=%q, want one /exit", err, f.typed)
			}
		})
	}
}

// entersTmux counts the Enters a --then follow-up got; mute shows no trace of
// the submitted message, only the emptied composer.
type entersTmux struct {
	delayedThenTmux
	enters int
	mute   bool
}

func (tmux *entersTmux) SendKey(ctx context.Context, target pfmcall.Target, key string) error {
	if key == "Enter" {
		tmux.enters++
	}
	return tmux.delayedThenTmux.SendKey(ctx, target, key)
}

func (tmux *entersTmux) CaptureScreen(ctx context.Context, target pfmcall.Target) (string, error) {
	if tmux.mute && tmux.submitted {
		return "Chat\n" + wrapComposer("❯", "", 60), nil
	}
	return tmux.delayedThenTmux.CaptureScreen(ctx, target)
}

// TestDeliverThenSkipsTheSecondEnterOnlyOnProof: the second Enter covers a
// swallowed first one, and goes out only where the composer still shows the text.
func TestDeliverThenSkipsTheSecondEnterOnlyOnProof(t *testing.T) {
	for _, row := range []struct {
		name   string
		mute   bool
		enters int
	}{{name: "the turn shows", enters: 1}, {name: "only an empty composer shows", mute: true, enters: 1}} {
		t.Run(row.name, func(t *testing.T) {
			tmux := &entersTmux{mute: row.mute}
			tmux.respawn = "claude"
			err := deliverThenOnFake(t, context.Background(), Request{
				Engine:     pfmengine.Claude,
				SocketPath: "/tmp/tmux-1000/probe-then-enters",
				Pane:       "%7",
				Then:       "continue the task",
			}, Options{ThenTries: 2}, tmux, promptReadyProc{&tmux.delayedThenTmux}, io.Discard)
			if err != nil || tmux.enters != row.enters {
				t.Fatalf("deliverThen = %v with %d Enters, want nil with %d", err, tmux.enters, row.enters)
			}
		})
	}
}

// TestTheReloadsProcessTableTellsAnUnreapedProcess: tmux keeps a remain-on-exit
// pane's dead process unreaped for up to seconds, and only this reader names it dead.
func TestTheReloadsProcessTableTellsAnUnreapedProcess(t *testing.T) {
	table := NewProcessTable("")
	if _, tells := table.(gather.ProcIdentity); !tells {
		t.Fatalf("%T reads no process identity: the exit wait would sit out its whole poll", table)
	}
}
