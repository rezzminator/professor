package reload

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// composerTmux is a reborn Claude's pane with a composer that edits: typed
// text lands in it, Ctrl+U and Backspace take text out, an Enter submits what
// it holds unless swallow still counts it.
type composerTmux struct {
	fakeReloadTmux
	clock    *clock.Fake
	draft    string
	turns    []string
	keys     []string
	swallow  int                               // Enters the chat drops
	before   string                            // typed by a person just ahead of the follow-up
	after    string                            // typed by a person just after a submitted one
	screen   func(draft string) (string, bool) // a frame in place of the composer's own
	typedAt  time.Time
	enterAt  time.Time
	readErrs time.Duration // how long after the typing every read fails
	slowKey  time.Duration // how long an Enter ahead of the follow-up takes to go
}

func (tmux *composerTmux) box() string {
	draft := strings.ReplaceAll(tmux.draft, "\n", "\n  ")
	return strings.Join(tmux.turns, "\n") + "\n────────\n❯ " + draft + "\n────────"
}

func (tmux *composerTmux) CaptureScreen(context.Context, pfmcall.Target) (string, error) {
	if !tmux.typedAt.IsZero() && tmux.clock.Now().Sub(tmux.typedAt) < tmux.readErrs {
		return "", errors.New("capture-pane: transient")
	}
	if tmux.screen != nil {
		if frame, replaced := tmux.screen(tmux.draft); replaced {
			return frame, nil
		}
	}
	return tmux.box(), nil
}

func (tmux *composerTmux) CaptureStyled(ctx context.Context, target pfmcall.Target) (string, error) {
	return tmux.CaptureScreen(ctx, target)
}

func (tmux *composerTmux) SendLiteral(_ context.Context, _ pfmcall.Target, text string) error {
	tmux.draft += tmux.before + text
	tmux.typedAt = tmux.clock.Now()
	return nil
}

func (tmux *composerTmux) SendKey(_ context.Context, _ pfmcall.Target, key string) error {
	tmux.keys = append(tmux.keys, key)
	switch key {
	case "C-u":
		tmux.draft = tmux.draft[:strings.LastIndex(tmux.draft, "\n")+1]
	case "BSpace":
		tmux.draft = tmux.draft[:max(0, len(tmux.draft)-1)]
	case "Enter":
		if tmux.typedAt.IsZero() {
			tmux.clock.Advance(tmux.slowKey)
		}
		tmux.enterAt = tmux.clock.Now()
		if tmux.draft == "" {
			return nil
		}
		if tmux.swallow > 0 {
			tmux.swallow--
			return nil
		}
		tmux.turns, tmux.draft = append(tmux.turns, tmux.draft), tmux.after
	}
	return nil
}

// TestDeliverThenAnswersForItsFollowUp: a follow-up ends as exactly one turn,
// or as an error with one copy of it named: never a second Enter on what the
// chat already took, never somebody's draft submitted, never "delivered" while
// it still sits there.
func TestDeliverThenAnswersForItsFollowUp(t *testing.T) {
	const then = "resume the port\nthen run the package tests"
	const saved = "; the prompt is being saved to probe-answers.then-failed so it is not lost"
	trust := "Trust this directory?\nDo you trust these settings\n  Enter to confirm"
	for _, row := range []struct {
		name string
		set  func(*composerTmux)
		// want is the error; empty when the follow-up became a turn.
		want   string
		enters int
		draft  string
		// took is how long the delivery waited, where the row pins it.
		took time.Duration
	}{
		{name: "taken at once", enters: 1, took: 150 * time.Millisecond},
		{
			// 200 ms to the input box, 25 ms to the text, 150 ms after the Enter.
			name: "an input box and its text drawn a little late", enters: 1, took: 375 * time.Millisecond,
			set: func(tmux *composerTmux) {
				start := tmux.clock.Now()
				tmux.screen = func(string) (string, bool) {
					if tmux.clock.Now().Sub(start) < 150*time.Millisecond {
						return "", true
					}
					return "────────\n❯ \n────────", !tmux.typedAt.IsZero() &&
						tmux.clock.Now().Sub(tmux.typedAt) < 20*time.Millisecond
				}
			},
		},
		{name: "one trust prompt asking two questions", enters: 2, set: func(tmux *composerTmux) {
			tmux.screen = func(string) (string, bool) { return trust, tmux.enterAt.IsZero() }
		}},
		{name: "a trust prompt slow to leave", enters: 2, set: func(tmux *composerTmux) {
			tmux.screen = func(string) (string, bool) {
				return trust, tmux.enterAt.IsZero() || tmux.typedAt.IsZero() &&
					tmux.clock.Now().Sub(tmux.enterAt) < 900*time.Millisecond
			}
		}},
		{name: "a trust prompt's Enter slow to go", enters: 2, set: func(tmux *composerTmux) {
			tmux.slowKey = 2 * time.Second
			tmux.screen = func(string) (string, bool) {
				return trust, tmux.enterAt.IsZero() || tmux.typedAt.IsZero() &&
					tmux.clock.Now().Sub(tmux.enterAt) < 900*time.Millisecond
			}
		}},
		{
			name: "a piece of it left after its Enter", enters: 1,
			set: func(tmux *composerTmux) {
				tmux.swallow = 100
				tmux.screen = func(draft string) (string, bool) {
					return "────────\n❯ resume the port\n────────", !tmux.enterAt.IsZero() && draft == then
				}
			},
			want: "reload --then: the composer never cleared after Enter; submission is unproven in \"%7\"; " +
				"it was taken back out of the composer" + saved,
		},
		{
			name: "a key landing ahead of it", enters: 0, draft: "x" + then,
			set: func(tmux *composerTmux) { tmux.before = "x" },
			want: "reload --then: the composer holds other text beside the follow-up; no Enter was pressed on it in \"%7\"; " +
				"it is still in the composer: send that copy or the saved one, never both" + saved,
		},
		{
			name: "its first line alone ever shown", enters: 0,
			set: func(tmux *composerTmux) {
				tmux.screen = func(draft string) (string, bool) {
					return "────────\n❯ resume the port\n────────", draft == then
				}
			},
			want: "reload --then: the follow-up never rendered in the composer; refusing blind Enter in \"%7\"; " +
				"it was taken back out of the composer" + saved,
		},
		{name: "reads failing for five seconds", enters: 1, set: func(tmux *composerTmux) { tmux.readErrs = 5 * time.Second }},
		{name: "a swallowed Enter", enters: 2, set: func(tmux *composerTmux) { tmux.swallow = 1 }},
		{
			name: "a person typing once it was taken, the first frame blank", enters: 1, draft: "my own draft",
			set: func(tmux *composerTmux) {
				tmux.after = "my own draft"
				tmux.screen = func(string) (string, bool) {
					return "", !tmux.enterAt.IsZero() && tmux.clock.Now().Sub(tmux.enterAt) < 300*time.Millisecond
				}
			},
		},
		{name: "a swallowed Enter behind a collapsed paste", enters: 2, set: func(tmux *composerTmux) {
			tmux.swallow = 1
			tmux.screen = func(draft string) (string, bool) {
				return "────────\n❯ [Pasted text #1 +1 lines]\n────────", !tmux.enterAt.IsZero() && draft != ""
			}
		}},
		{
			name: "no composer drawn again after its Enter", enters: 1,
			set: func(tmux *composerTmux) {
				tmux.screen = func(string) (string, bool) { return "Working", !tmux.enterAt.IsZero() }
			},
			want: "reload --then: the composer never cleared after Enter; submission is unproven in \"%7\"; " +
				"the composer does not show it: should it appear, delete it or the saved copy" + saved,
		},
		{
			name: "every Enter swallowed", enters: 24, set: func(tmux *composerTmux) { tmux.swallow = 100 },
			want: "reload --then: the composer never cleared after Enter; submission is unproven in \"%7\"; " +
				"it was taken back out of the composer" + saved,
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			fake := clock.NewFake(time.Unix(1, 0))
			tmux := &composerTmux{clock: fake}
			if row.set != nil {
				row.set(tmux)
			}
			proc := fakeReloadProc{
				pids: []int{801},
				argv: map[int][]string{801: {"claude"}},
				stat: map[int]gather.ProcStat{801: {ParentPID: 700}},
			}
			err := deliverThenOnFake(t, context.Background(), Request{
				Engine: pfmengine.Claude, SocketPath: "/tmp/tmux-1000/probe-answers", Pane: "%7", Then: then,
			}, Options{ThenTries: 5, Clock: fake}, tmux, proc, io.Discard)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if took := fake.Now().Sub(time.Unix(1, 0)); row.took != 0 && took != row.took {
				t.Fatalf("deliverThen waited %v, want %v", took, row.took)
			}
			turns := []string{then}
			if row.want != "" {
				turns = nil
			}
			if row.name == "no composer drawn again after its Enter" {
				turns = []string{then}
			}
			if got != row.want || !slices.Equal(tmux.turns, turns) || countKey(tmux.keys, "Enter") != row.enters ||
				tmux.draft != row.draft {
				t.Fatalf("deliverThen = %q\nwant         %q\nturns %q keys %q draft %q, want %q, %d Enters, draft %q",
					got, row.want, tmux.turns, tmux.keys, tmux.draft, turns, row.enters, row.draft)
			}
		})
	}
}

// TestPastedEnterReadsTheComposerAgain: the wait ahead of a pasted
// follow-up's Enter is time its owner can type in, so the Enter goes out only
// on a read taken after it.
func TestPastedEnterReadsTheComposerAgain(t *testing.T) {
	const then = "resume the port"
	for _, row := range []struct {
		name, later string
		want        composerHold
	}{
		{name: "a person typed", later: then + " and mine", want: holdMixed},
		{name: "a person erased it", later: "", want: holdNone},
	} {
		t.Run(row.name, func(t *testing.T) {
			fake := clock.NewFake(time.Unix(1, 0))
			tmux := &composerTmux{clock: fake, draft: then}
			tmux.screen = func(string) (string, bool) {
				return "────────\n❯ " + row.later + "\n────────", fake.Now().
					Sub(time.Unix(1, 0)) >=
					150*time.Millisecond
			}
			request := Request{
				Engine:     pfmengine.Codex,
				SocketPath: "/tmp/tmux-1000/probe-pasted",
				Pane:       "%7",
				Then:       then,
			}
			draft := thenDraft{
				text: then, engine: request.Engine, pane: tmuxPane(request, tmux), clock: fake, stderr: io.Discard,
			}
			var submitted bool
			var hold composerHold
			var err error
			testwait.Drive(t, "the pasted follow-up's submit", fake, func() {
				submitted, hold, err = draft.submit(context.Background(), "", pastedPresses)
			})
			if submitted || hold != row.want || err != nil || len(tmux.keys) != 0 {
				t.Fatalf("submit = %t, %d, %v after keys %q, want unsent, %d and no key",
					submitted, hold, err, tmux.keys, row.want)
			}
		})
	}
}
