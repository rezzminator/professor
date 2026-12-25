package reload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

type failedThenDisplayTmux struct {
	fakeReloadTmux
	displayErr error
}

func (tmux *failedThenDisplayTmux) Display(ctx context.Context, socket, pane, message string) error {
	_ = tmux.fakeReloadTmux.Display(ctx, socket, pane, message)
	return tmux.displayErr
}

func TestRunMarksFailedThenOnlyWhenPaneWasTold(t *testing.T) {
	for _, displayErr := range []error{nil, errors.New("display failed")} {
		dir := t.TempDir()
		tmux := &failedThenDisplayTmux{displayErr: displayErr}
		_, err := runOnFake(t, context.Background(), Request{
			Engine: pfmengine.Claude, SocketPath: "/tmp/probe-then", Pane: "%7",
			SessionID: "11111111-1111-4111-8111-111111111111", Account: 1,
			AccountIDs: []int{1}, Then: "follow up",
		}, Options{SIDDir: dir, Delay: -1, Poll: -1, ExitTries: 2, ThenTries: 1},
			tmux, fakeReloadProc{}, io.Discard)
		if err == nil || PaneTold(err) != (displayErr == nil) {
			t.Fatalf("displayErr=%v runErr=%v paneTold=%t", displayErr, err, PaneTold(err))
		}
		if content, readErr := os.ReadFile(
			filepath.Join(dir, "probe-then.then-failed"),
		); readErr != nil ||
			string(content) != "follow up\n" {
			t.Fatalf("sentinel=%q error=%v", content, readErr)
		}
	}
}

func TestDeliverThenRecognizesTheCodexComposerMarker(t *testing.T) {
	tmux := &delayedThenTmux{marker: "›"}
	tmux.respawn = "codex"
	proc := fakeReloadProc{
		pids: []int{801},
		argv: map[int][]string{801: {"codex"}},
		stat: map[int]gather.ProcStat{801: {ParentPID: 700}},
	}
	err := deliverThenOnFake(t,
		context.Background(),
		Request{
			Engine: pfmengine.Codex, SocketPath: "/tmp/tmux-1000/probe-codex-then", Pane: "%7",
			Then: "continue the task",
		},
		// A Codex follow-up is pasted (then_paste.go); the fake draws the
		// pasted text as its draft the same way it draws typed text.
		Options{ThenTries: 2},
		tmux,
		proc,
		io.Discard,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !tmux.ready || !tmux.submitted {
		t.Fatalf("ready=%t submitted=%t", tmux.ready, tmux.submitted)
	}
}

func TestRunRefreshesThePanePIDAfterRespawnBeforeSubmittingThen(t *testing.T) {
	tmux := &respawnPIDTmux{oldPID: 700, newPID: 900}
	_, err := runOnFake(t,
		context.Background(),
		Request{
			Engine:     pfmengine.Claude,
			SocketPath: "/tmp/tmux-1000/probe-reload-then-pid",
			Pane:       "%7",
			SessionID:  "11111111-1111-4111-8111-111111111111",
			CWD:        "/jail/project",
			Account:    2,
			AccountIDs: []int{2},
			Then:       "continue the task",
		},
		Options{SIDDir: t.TempDir(), Delay: -1, Poll: -1, ExitTries: 2, ThenTries: 2},
		tmux,
		respawnPromptProc{tmux: tmux},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !tmux.submitted {
		t.Fatal("--then was not submitted after the pane process changed")
	}
}

func TestFailedThenWritesTheRecoverableSentinel(t *testing.T) {
	dir := t.TempDir()
	tmux := &fakeReloadTmux{}
	request := Request{
		SocketPath: "/tmp/tmux-1000/probe-reload",
		Pane:       "%7",
		Then:       "continue the task",
	}
	if err := failThen(context.Background(), request, dir, tmux, "input box missing"); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(dir, "probe-reload.then-failed"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "continue the task\n" || len(tmux.displays) != 1 {
		t.Fatalf("sentinel=%q displays=%q", content, tmux.displays)
	}
	request.Then = "and the next one"
	if err := failThen(context.Background(), request, dir, tmux, "input box missing"); err != nil {
		t.Fatal(err)
	}
	content, err = os.ReadFile(filepath.Join(dir, "probe-reload.then-failed"))
	if want := "continue the task\nand the next one\n"; err != nil || string(content) != want {
		t.Fatalf("sentinel=%q (%v), want %q", content, err, want)
	}
	var told strings.Builder
	for _, message := range []string{"first stored", "first stored", "second stored"} {
		if err := storeThen(dir, "seat-1", thenBackstop{Message: message}, &told); err != nil {
			t.Fatal(err)
		}
	}
	earlier := ThenBackstopPath(dir, "seat-1") + "-failed"
	content, err = os.ReadFile(earlier)
	if want := "pfm chat reload: an earlier unsent --then message is saved in " + earlier + "\n"; err != nil ||
		string(content) != "first stored\n" || told.String() != want {
		t.Fatalf(
			"%s=%q (%v) told %q, want the replaced message once, told %q",
			earlier,
			content,
			err,
			told.String(),
			want,
		)
	}
}

// A wrapped prompt's tail must prove delivery even though the marker is only
// on the first composer row.
func TestDeliverThenSubmitsAPromptThatWrapsAcrossComposerLines(t *testing.T) {
	const then = "Continue the flight: read the run ledger end to end, " +
		"execute the remaining tasks, and write the zero-gap task file to the " +
		"flight directory before presenting the user gate."
	tmux := &delayedThenTmux{}
	tmux.respawn = "claude"
	proc := fakeReloadProc{
		pids: []int{801},
		argv: map[int][]string{801: {"claude"}},
		stat: map[int]gather.ProcStat{801: {ParentPID: 700}},
	}
	err := deliverThenOnFake(t,
		context.Background(),
		Request{
			Engine: pfmengine.Claude, SocketPath: "/tmp/tmux-1000/probe-wrapped-then", Pane: "%7",
			Then: then,
		},
		Options{ThenTries: 2},
		tmux,
		proc,
		io.Discard,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !tmux.submitted {
		t.Fatal("a wrapped --then prompt was never submitted — Enter was withheld from a prompt that had fully landed")
	}
}

// busyThenIdleTmux shows the caller's own turn still running for the first
// busyCaptures captures — the state the worker actually wakes up in, since the
// Bash call that scheduled it is part of that turn — and idle afterwards. It
// records how many captures had happened when /exit was typed.
type busyThenIdleTmux struct {
	fakeReloadTmux
	busyCaptures int
	captures     int
	typedAfter   int
}

func (tmux *busyThenIdleTmux) CaptureScreen(context.Context, pfmcall.Target) (string, error) {
	tmux.captures++
	if tmux.captures <= tmux.busyCaptures {
		return "Claude\n✻ Thinking… (12s · ↓ 1.2k tokens · esc to interrupt)\n❯ ", nil
	}
	return tmux.fakeReloadTmux.CaptureScreen(context.Background(), pfmcall.Target{})
}

func (tmux *busyThenIdleTmux) SendLiteral(ctx context.Context, target pfmcall.Target, value string) error {
	if value == "/exit" {
		tmux.typedAfter = tmux.captures
	}
	return tmux.fakeReloadTmux.SendLiteral(ctx, target, value)
}

// stuckExitTmux renders the typed /exit in the composer and never dies on
// Enter — the incident shape: a chat that did not take the /exit and sat with
// it in the input box. Backspaces erase the typed text one rune at a time.
type stuckExitTmux struct {
	fakeReloadTmux
	keys []string
}

func (tmux *stuckExitTmux) CaptureScreen(context.Context, pfmcall.Target) (string, error) {
	return "Claude\n❯ " + tmux.literal, nil
}

func (tmux *stuckExitTmux) SendKey(_ context.Context, _ pfmcall.Target, key string) error {
	tmux.keys = append(tmux.keys, key)
	if key == "BSpace" && tmux.literal != "" {
		tmux.literal = tmux.literal[:len(tmux.literal)-1]
	}
	return nil
}

func reloadIdleWaitRequest(socket string) Request {
	return Request{
		Engine: pfmengine.Claude, SocketPath: socket, Pane: "%7",
		SessionID: "11111111-1111-4111-8111-111111111111", CWD: "/jail/project",
		Account: 2, AccountIDs: []int{2}, Machine: reloadTestMachine("", os.Getenv(paths.EnvHome)),
	}
}

type guardedThenTmux struct {
	delayedThenTmux
	before   string
	styled   string
	styleErr error
}

func (tmux *guardedThenTmux) CaptureScreen(ctx context.Context, target pfmcall.Target) (string, error) {
	if tmux.literal == "" {
		return tmux.before, nil
	}
	return tmux.delayedThenTmux.CaptureScreen(ctx, target)
}

func (tmux *guardedThenTmux) CaptureStyled(context.Context, pfmcall.Target) (string, error) {
	return tmux.styled, tmux.styleErr
}

func TestDeliverThenPreservesResumedDraft(t *testing.T) {
	for _, engine := range []pfmengine.ID{pfmengine.Claude, pfmengine.Codex} {
		for _, tc := range []struct {
			name     string
			plain    string
			styled   string
			styleErr error
			want     string
		}{
			{name: "draft", plain: "human draft", styled: "human draft", want: "reload --then: composer holds a draft: \"human draft\"; nothing was typed and the draft is preserved (dim placeholder text is exempt)"},
			{name: "bounded-draft", plain: strings.Repeat("x", 80) + "TAIL_NOT_LOGGED", styled: strings.Repeat("x", 80) + "TAIL_NOT_LOGGED", want: "reload --then: composer holds a draft: \"xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\"; nothing was typed and the draft is preserved (dim placeholder text is exempt)"},
			{name: "dim-hint", plain: "Try running tests", styled: "\x1b[2mTry running tests\x1b[0m"},
			{name: "same-text-user-draft", plain: "Try running tests", styled: "Try running tests", want: "reload --then: composer holds a draft: \"Try running tests\"; nothing was typed and the draft is preserved (dim placeholder text is exempt)"},
			{name: "wrapped-draft", plain: "\n  human draft", styled: "\n  human draft", want: "reload --then: composer holds a draft: \"human draft\"; nothing was typed and the draft is preserved (dim placeholder text is exempt)"},
			{name: "marker-in-draft", plain: "\n  human draft\n" + "❯ ", styled: "\n  human draft\n" + "❯ ", want: "reload --then: composer holds a draft: \"human draft ❯\"; nothing was typed and the draft is preserved (dim placeholder text is exempt)"},
			{name: "wrapped-dim-hint", plain: "\n  Try running tests", styled: "\n  \x1b[2mTry running tests\x1b[0m"},
			{name: "style-error", plain: "human draft", styleErr: errors.New("styling lost"), want: "reload --then: read composer styling (draft \"human draft\"): styling lost"},
		} {
			t.Run(string(engine)+"/"+tc.name, func(t *testing.T) {
				marker, binary := "❯", "claude"
				if engine == pfmengine.Codex {
					marker, binary = "›", "codex"
				}
				tmux := &guardedThenTmux{
					delayedThenTmux: delayedThenTmux{marker: marker},
					before:          "────────\n" + marker + " " + tc.plain + "\n────────",
					styled:          "────────\n" + marker + " " + tc.styled + "\n────────",
					styleErr:        tc.styleErr,
				}
				tmux.respawn = binary
				proc := fakeReloadProc{
					pids: []int{801}, argv: map[int][]string{801: {binary}},
					stat: map[int]gather.ProcStat{801: {ParentPID: 700}},
				}
				clk := clock.NewFake(time.Unix(0, 0))
				var err error
				testwait.Drive(t, "reload to run through its waits", clk, func() {
					err = deliverThenOnFake(t, context.Background(), Request{
						Engine: engine, SocketPath: "/tmp/probe-draft", Pane: "%7", Then: "wake up",
					}, Options{ThenTries: 2, Clock: clk}, tmux, proc, io.Discard)
				})
				if tc.want == "" {
					if err != nil || !tmux.submitted {
						t.Fatalf("dim hint blocked delivery: submitted=%t err=%v", tmux.submitted, err)
					}
					return
				}
				if got := fmt.Sprint(err); got != tc.want {
					t.Fatalf("deliverThen error = %q, want %q", got, tc.want)
				}
				if tmux.literal != "" || tmux.submitted {
					t.Fatalf("follow-up mashed into draft: literal=%q submitted=%t", tmux.literal, tmux.submitted)
				}
			})
		}
	}
}
