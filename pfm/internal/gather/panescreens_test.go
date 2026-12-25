package gather

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// The joined call answers the listing and one screen; whatever it does not
// answer is TmuxProbe's to ask, and its answer or failure is the one returned.
func TestPaneScreensListPanes(t *testing.T) {
	line := func(socket, pane string) string {
		return strings.Join([]string{
			socket, "@1", "name", "title", "/dev/pts/7", "77", pane, "1", "/work", "claude", "0", "0",
		}, "\x1f") + "\n"
	}
	const chat, codex = "cc-1800000001-42-1", "cx-1800000001-42-1"
	both := line(chat, "%3") + line(chat, "%4")
	refused := deps.RunResult{Stderr: []byte("no server running on x\n"), ExitCode: 1}
	const joined, listed, captured = "list-panes display-message capture-pane", "list-panes", "capture-pane"
	for _, tc := range []struct {
		name    string
		socket  string
		answers map[string]deps.RunResult // by the calls subcommands
		calls   []string
		panes   []string
		wantErr error
		screens map[string]string // pane id to CapturePane's answer
	}{
		{
			name: "one call answers both", socket: chat,
			answers: map[string]deps.RunResult{
				joined:   {Stdout: []byte(both + "pfm-screen %4\npfm-screen %9\nchat\n\n")},
				captured: {Stdout: []byte("other\n")},
			},
			calls: []string{joined, captured}, panes: []string{"%3", "%4"},
			screens: map[string]string{"%4": "pfm-screen %9\nchat\n\n", "%3": "other\n"},
		},
		{
			name: "an empty screen is a screen", socket: chat,
			answers: map[string]deps.RunResult{joined: {Stdout: []byte(both + "pfm-screen %3\n")}},
			calls:   []string{joined}, panes: []string{"%3", "%4"}, screens: map[string]string{"%3": ""},
		},
		{
			name: "no session of the chat's name", socket: chat,
			answers: map[string]deps.RunResult{
				joined: {Stdout: []byte(both), Stderr: []byte("can't find session\n"), ExitCode: 1},
				listed: {Stdout: []byte(line(chat, "%5"))}, captured: {Stdout: []byte("late\n")},
			},
			calls: []string{joined, listed, captured}, panes: []string{"%5"}, screens: map[string]string{"%5": "late\n"},
		},
		{
			name: "a joined call that failed holds no screen it printed", socket: chat,
			answers: map[string]deps.RunResult{
				joined: {Stdout: []byte(both + "pfm-screen %3\nhalf\n"), ExitCode: 1},
				listed: {Stdout: []byte(line(chat, "%3"))}, captured: {Stdout: []byte("whole\n")},
			},
			calls: []string{joined, listed, captured}, panes: []string{"%3"}, screens: map[string]string{"%3": "whole\n"},
		},
		{
			name: "an answer with no screen line", socket: chat,
			answers: map[string]deps.RunResult{joined: {}, listed: {Stdout: []byte(line(chat, "%5"))}},
			calls:   []string{joined, listed}, panes: []string{"%5"},
		},
		{
			name: "no server", socket: chat,
			answers: map[string]deps.RunResult{joined: refused, listed: refused},
			calls:   []string{joined, listed, listed}, wantErr: ErrServerGone,
		},
		{
			name: "a codex server is only listed", socket: codex,
			answers: map[string]deps.RunResult{listed: {Stdout: []byte(line(codex, "%5"))}},
			calls:   []string{listed}, panes: []string{"%5"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			fake := &deps.FakeRunner{}
			fake.Handle(nil, func(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
				var verbs []string
				for index, argument := range call.Argv {
					// Both screen calls aim at the session named for the socket, or at the pane asked for.
					if argument == "-t" && !strings.HasPrefix(call.Argv[index+1], "%") &&
						call.Argv[index+1] != "="+tc.socket+":" {
						t.Errorf("tmux target %q, want =%s:", call.Argv[index+1], tc.socket)
					}
					if slices.Contains([]string{"list-panes", "display-message", "capture-pane"}, argument) {
						verbs = append(verbs, argument)
					}
				}
				calls = append(calls, strings.Join(verbs, " "))
				return tc.answers[calls[len(calls)-1]], nil
			})
			ctx := pfmtmux.WithClientRunner(context.Background(), fake)
			tmux := newPaneScreens(TmuxProbe{TmuxDir: "/jail"})
			panes, err := tmux.ListPanes(ctx, tc.socket)
			var ids []string
			for index := range panes {
				ids = append(ids, panes[index].PaneID)
			}
			if !errors.Is(err, tc.wantErr) || !slices.Equal(ids, tc.panes) {
				t.Fatalf("ListPanes = %q, %v; want %q, %v", ids, err, tc.panes, tc.wantErr)
			}
			for pane, want := range tc.screens {
				if got, err := tmux.CapturePane(ctx, tc.socket, pane); err != nil || got != want {
					t.Errorf("CapturePane(%s) = %q, %v; want %q", pane, got, err, want)
				}
			}
			if !slices.Equal(calls, tc.calls) {
				t.Errorf("tmux calls %q, want %q", calls, tc.calls)
			}
		})
	}
}

// A screen is held for its own server: another server's pane of the same id is asked for.
func TestPaneScreensHoldAScreenPerServer(t *testing.T) {
	const first, second = "cc-1800000001-42-1", "cc-1800000002-43-1"
	listing := strings.Join([]string{
		first, "@1", "name", "title", "/dev/pts/7", "77", "%3", "1", "/work", "claude", "0", "0",
	}, "\x1f") + "\n"
	fake := &deps.FakeRunner{}
	fake.Handle(nil, func(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
		if slices.Contains(call.Argv, "list-panes") {
			return deps.RunResult{Stdout: []byte(listing + "pfm-screen %3\nfirst's\n")}, nil
		}
		return deps.RunResult{Stdout: []byte("second's\n")}, nil
	})
	ctx := pfmtmux.WithClientRunner(context.Background(), fake)
	tmux := newPaneScreens(TmuxProbe{TmuxDir: "/jail"})
	if _, err := tmux.ListPanes(ctx, first); err != nil {
		t.Fatal(err)
	}
	if got, err := tmux.CapturePane(ctx, second, "%3"); err != nil || got != "second's\n" {
		t.Fatalf("CapturePane(%s) = %q, %v; want that server's own screen", second, got, err)
	}
}

// A stopped server costs one bound and is named so: the plain listing is not
// asked to wait it out again.
func TestPaneScreensNameAStoppedServer(t *testing.T) {
	fake := clock.NewFake(time.Unix(0, 0))
	runner := testjail.HungTmuxRunner(0)
	ctx := WithProbeClock(pfmtmux.WithClientRunner(context.Background(), runner), fake)
	var err error
	testwait.Drive(t, "the joined listing to end at its bound", fake, func() {
		_, err = newPaneScreens(TmuxProbe{TmuxDir: "/jail"}).ListPanes(ctx, "cc-1800000001-42-1")
	})
	const want = "tmux server did not answer within 2s: cc-1800000001-42-1"
	if !errors.Is(err, ErrServerUnresponsive) || err.Error() != want || len(runner.Calls()) != 1 {
		t.Fatalf("ListPanes = %v after %d calls, want %q after one", err, len(runner.Calls()), want)
	}
}
