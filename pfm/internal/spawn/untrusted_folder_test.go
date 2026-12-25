package spawn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// untrustedCodex is fakeCodex in a folder it does not trust, as a live 0.159.0
// pane played it: the folder-trust dialog (its option key "1" trusts the
// folder and starts a thread; Escape leads on to a Read Only composer with no
// thread), and a composer that answers /rename with codexNoThread and only
// queues a prompt — the composer empties, so the prompt looks submitted.
// holdsTrust is a dialog that ignores its option key.
type untrustedCodex struct {
	*fakeCodex

	trustAsked bool
	holdsTrust bool
	noThread   bool
	noticed    bool
}

const untrustedDialog = "  Folder access\n  /work/alpha\n" +
	"  Trust this folder? Codex can read, edit, and run files here, subject to your permission settings.\n" +
	"› 1. Trust and continue\n  2. Back to Agent Command Center\n  enter continue · esc back\n"

func newUntrustedCodex() *untrustedCodex {
	return &untrustedCodex{fakeCodex: newFakeCodex(), noThread: true}
}

func (fake *untrustedCodex) Pane(socket, pane string) (pfmcall.Screen, pfmcall.Target, error) {
	return fake, fakeTarget(socket, pane), nil
}

func (fake *untrustedCodex) CaptureScreen(ctx context.Context, target pfmcall.Target) (string, error) {
	fake.mutex.Lock()
	trustAsked, noticed := fake.trustAsked, fake.noticed
	fake.mutex.Unlock()
	if trustAsked {
		return untrustedDialog, nil
	}
	capture, err := fake.fakeCodex.CaptureScreen(ctx, target)
	if err != nil || !noticed {
		return capture, err
	}
	return "■ " + codexNoThread + "\n" + capture, nil
}

func (fake *untrustedCodex) SendKey(ctx context.Context, target pfmcall.Target, key string) error {
	fake.mutex.Lock()
	switch {
	case fake.trustAsked:
		fake.keys = append(fake.keys, "key:"+key)
		switch {
		case key == "Escape":
			fake.trustAsked = false
		case key == "1" && !fake.holdsTrust:
			fake.trustAsked, fake.noThread = false, false
		}
		fake.mutex.Unlock()
		return nil
	case fake.noThread && key == "Enter" && (fake.stage == "offered" || fake.composer != ""):
		fake.keys = append(fake.keys, "key:"+key)
		fake.noticed = true
		fake.stage, fake.composer = "composer", ""
		fake.mutex.Unlock()
		return nil
	}
	fake.mutex.Unlock()
	return fake.fakeCodex.SendKey(ctx, target, key)
}

func requireUntrustedRefusal(t *testing.T, result Result, err error, want string) {
	t.Helper()
	if got := fmt.Sprint(err); got != want {
		t.Fatalf("Run() error = %q, want %q (result %#v)", got, want, result)
	}
}

func TestCodexWithoutAThreadFailsAtRename(t *testing.T) {
	fake := newUntrustedCodex()
	result, err := Run(context.Background(), fake, codexRequest())
	requireUntrustedRefusal(
		t,
		result,
		err,
		"the folder /work/alpha is untrusted, so Codex has no active thread: it answers \"No active thread is available.\" and the first prompt only queues; trust the folder by running codex there yourself, then start the chat again (the thread-less chat is still at tmux -L cx-1-2-3 attach -t cx-1-2-3)",
	)
	if countKey(fake.keys, "literal:/rename") != 1 {
		t.Fatalf("a thread-less Codex was asked to rename more than once: %v", fake.keys)
	}
	for _, key := range fake.keys {
		if strings.HasPrefix(key, "paste:") {
			t.Fatalf("the first prompt was pasted into a thread-less Codex: %v", fake.keys)
		}
	}
}

func TestCodexWithoutAThreadFailsAtThePrompt(t *testing.T) {
	fake := newUntrustedCodex()
	fake.offersRename = false
	result, err := Run(context.Background(), fake, codexRequest())
	requireUntrustedRefusal(
		t,
		result,
		err,
		"the folder /work/alpha is untrusted, so Codex has no active thread: it answers \"No active thread is available.\" and the first prompt only queues; trust the folder by running codex there yourself, then start the chat again (the thread-less chat is still at tmux -L cx-1-2-3 attach -t cx-1-2-3)",
	)
}

// TestCodexFolderTrustDialogIsNeverEscaped is 0.159's "Trust this folder?"
// dialog: pfm trusts the folder by the dialog's own option key, exactly as it
// accepts the older "1. Yes, continue", then renames and prompts. Escape there
// would leave a thread-less Read Only composer.
func TestCodexFolderTrustDialogIsNeverEscaped(t *testing.T) {
	fake := newUntrustedCodex()
	fake.trustAsked = true
	result, err := Run(context.Background(), fake, codexRequest())
	if err != nil {
		t.Fatalf("Run() error = %v, keys=%v", err, fake.keys)
	}
	if len(fake.keys) == 0 || fake.keys[0] != "key:1" {
		t.Fatalf("trust dialog keys=%v, want its option key 1 first", fake.keys)
	}
	if countKey(fake.keys, "key:Escape") != 0 {
		t.Fatalf("the folder-trust dialog was escaped: %v", fake.keys)
	}
	if !result.Named || !result.Prompted || len(result.Warnings) != 0 {
		t.Fatalf("result = %#v, keys=%v", result, fake.keys)
	}
}

// TestCodexFolderTrustDialogThatHoldsFailsLoudly is a dialog that ignores its
// option key: nothing is typed into it, nothing escapes it, and the spawn
// fails naming the untrusted folder instead of reporting a chat started.
func TestCodexFolderTrustDialogThatHoldsFailsLoudly(t *testing.T) {
	fake := newUntrustedCodex()
	fake.trustAsked, fake.holdsTrust = true, true
	result, err := Run(context.Background(), fake, codexRequest())
	requireUntrustedRefusal(
		t,
		result,
		err,
		"the folder /work/alpha is untrusted, so Codex has no active thread: it answers \"No active thread is available.\" and the first prompt only queues; trust the folder by running codex there yourself, then start the chat again (the thread-less chat is still at tmux -L cx-1-2-3 attach -t cx-1-2-3)",
	)
	for _, key := range fake.keys {
		if key != "key:1" {
			t.Fatalf("a held trust dialog got more than its option key: %v", fake.keys)
		}
	}
	if count := countKey(fake.keys, "key:1"); count == 0 || count > startupEscapes {
		t.Fatalf("option key presses = %d, want 1..%d: %v", count, startupEscapes, fake.keys)
	}
}

func TestCodexWithAThreadStillStarts(t *testing.T) {
	fake := newUntrustedCodex()
	fake.noThread = false
	result, err := Run(context.Background(), fake, codexRequest())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !result.Named || !result.Prompted || len(result.Warnings) != 0 {
		t.Fatalf("result = %#v", result)
	}
}

func TestCodexFolderUntrustedReadsOnlyTheNotice(t *testing.T) {
	cases := []struct {
		name    string
		capture string
		want    bool
	}{
		{"the notice", "codex\n■ " + codexNoThread + "\n› \n" + fakeStatusLine, true},
		{"the trust dialog", untrustedDialog, true},
		{"an idle composer", "codex\n› Ask Codex to do anything\n" + fakeStatusLine, false},
		{"a prompt quoting the notice", "codex\n› " + codexNoThread + "\n" + fakeStatusLine, false},
		{"a transcript naming the notice", "• Codex answers " + codexNoThread + " there\n› \n" + fakeStatusLine, false},
		{"the title without its choice", "  Trust this folder? is what it asked\n› \n" + fakeStatusLine, false},
	}
	for _, testCase := range cases {
		if got := codexFolderUntrusted(testCase.capture); got != testCase.want {
			t.Errorf("%s: codexFolderUntrusted = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

func TestCodexFolderTrustKeyReadsTheDialogsOwnOption(t *testing.T) {
	cases := []struct {
		name    string
		capture string
		want    string
	}{
		{"the dialog", untrustedDialog, "1"},
		{"the row renumbered", strings.Replace(untrustedDialog, "1. Trust", "2. Trust", 1), "2"},
		{"the row not selected", strings.Replace(untrustedDialog, "› 1. Trust", "  1. Trust", 1), "1"},
		{"the row without the title", "› 1. Trust and continue\n  2. Back to Agent Command Center\n", ""},
		{"the title without the row", "  Trust this folder? is what it asked\n› \n" + fakeStatusLine, ""},
		{"the older trust dialog", codexTrustQuestion + "\n› " + codexTrustYes + "\n", ""},
	}
	for _, testCase := range cases {
		if got := codexFolderTrustKey(testCase.capture); got != testCase.want {
			t.Errorf("%s: codexFolderTrustKey = %q, want %q", testCase.name, got, testCase.want)
		}
		if key := startupOverlayKey(testCase.capture); testCase.want != "" && key != testCase.want {
			t.Errorf("%s: startupOverlayKey = %q, want %q", testCase.name, key, testCase.want)
		}
	}
}

// blindAfterPrompt is a Codex chat whose pane stops answering captures once the
// first prompt was pasted: the chat is running, only its thread is unverified.
type blindAfterPrompt struct{ *fakeCodex }

func (fake *blindAfterPrompt) Pane(socket, pane string) (pfmcall.Screen, pfmcall.Target, error) {
	return fake, fakeTarget(socket, pane), nil
}

func (fake *blindAfterPrompt) CaptureScreen(ctx context.Context, target pfmcall.Target) (string, error) {
	fake.mutex.Lock()
	pasted := false
	for _, key := range fake.keys {
		pasted = pasted || strings.HasPrefix(key, "paste:")
	}
	fake.mutex.Unlock()
	if pasted {
		return "", errors.New("pane capture failed")
	}
	return fake.fakeCodex.CaptureScreen(ctx, target)
}

// TestCodexThreadCheckThatCannotReadTheScreenWarnsAndKeepsTheChat: a screen the
// thread check cannot read leaves a chat that is already running reported as
// started, with the unverified thread named, never as a failed spawn.
func TestCodexThreadCheckThatCannotReadTheScreenWarnsAndKeepsTheChat(t *testing.T) {
	result, err := Run(context.Background(), &blindAfterPrompt{newFakeCodex()}, codexRequest())
	if err != nil {
		t.Fatalf("Run() reported a running chat as failed: %v", err)
	}
	want := "could not read the Codex chat on socket cx-1-2-3 to confirm it started a thread: " +
		"pane capture failed; the chat is running, unverified"
	if len(result.Warnings) == 0 || result.Warnings[0] != want || !result.Named {
		t.Fatalf("result = %#v, want Named with first warning %q", result, want)
	}
}

func TestCodexTrustDialogUsesAffirmativeEnter(t *testing.T) {
	fake := newFakeCodex()
	fake.trustModal = true
	result, err := Run(context.Background(), fake, codexRequest())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !result.Named || !result.Prompted || fake.dead {
		t.Fatalf("trust launch result=%#v dead=%v keys=%v", result, fake.dead, fake.keys)
	}
	if len(fake.keys) == 0 || fake.keys[0] != "key:Enter" {
		t.Fatalf("trust dialog keys=%v, want affirmative Enter first", fake.keys)
	}
}

// codexHeldStarts are dialogs holding a fresh chat, one screen each, with the
// one key the startup wait clears each with: none for sign-in.
var codexHeldStarts = []struct{ name, screen, key string }{
	{
		"hooks review",
		"  Hooks need review\n\n› 1. Review hooks\n  2. Trust all and continue\n\n  enter confirm · esc skip\n",
		"Escape",
	},
	{"folder trust", untrustedDialog, "1"},
	{
		"older folder trust",
		"Do you trust the contents of this directory?\n› 1. Yes, continue\n  2. No, quit\n\n  Press enter to continue\n",
		"Enter",
	},
	{"update prompt", "  Update now (runs `npm install`)\n› 1. Update now\n  2. Skip\n", "Escape"},
	{"sign-in", "Choose how you want to use Codex.\n> 1. Sign in with an account\n  2. Use an API key\n", ""},
	{"unnamed dialog", "  Pick\n› 1. Red\n  2. Blue\n  enter continue · esc back\n", "Escape"},
}

// TestRunPressesNoKeyIntoAHeldStart: the sign-in screen gets no key and the
// chat stays running for its person; every other startup dialog gets its one
// key, and the chat starts.
func TestRunPressesNoKeyIntoAHeldStart(t *testing.T) {
	for _, held := range codexHeldStarts {
		t.Run(held.name, func(t *testing.T) {
			fake := newFakeCodex()
			fake.held, fake.clearsOn = held.screen, held.key
			result, err := Run(context.Background(), fake, codexRequest())
			if err != nil {
				t.Fatalf("result = %#v, err = %v", result, err)
			}
			if held.key == "" {
				if result.Named || result.Prompted || len(fake.keys) != 0 {
					t.Fatalf("result = %#v, keys = %v, want a running chat sent nothing", result, fake.keys)
				}
				return
			}
			if len(fake.keys) == 0 || fake.keys[0] != "key:"+held.key || !result.Named || !result.Prompted {
				t.Fatalf("result = %#v, keys = %v, want key:%s first and a started chat", result, fake.keys, held.key)
			}
		})
	}
}

// TestRenameCodexPressesNoKeyIntoAHeldDialog: a rename of a running chat
// dismisses nothing.
func TestRenameCodexPressesNoKeyIntoAHeldDialog(t *testing.T) {
	for _, held := range codexHeldStarts {
		fake := newFakeCodex()
		fake.held, fake.clearsOn = held.screen, held.key
		warning, err := RenameCodex(
			context.Background(), fake, fakeTarget("cx-1-2-3", "%1"), "worker", testTimings(), Trace{},
		)
		if err != nil || warning == "" || len(fake.keys) != 0 {
			t.Errorf(
				"%s: warning = %q, err = %v, keys = %v, want a warning and no key",
				held.name,
				warning,
				err,
				fake.keys,
			)
		}
	}
}

// The spawn's screen door reads before every key but BSpace: a dialog that
// arrives mid-rename or mid-submit gets neither Enter nor Escape.
func TestStartKeyGuardPressesNothingOnAHeldStart(t *testing.T) {
	ctx := context.Background()
	for _, key := range []string{"Enter", "Escape", "1"} {
		for _, held := range codexHeldStarts {
			fake := newFakeCodex()
			fake.held = held.screen
			err := guardStartKeys(fake, pfmengine.Codex).SendKey(ctx, fakeTarget("cx-1-2-3", "%1"), key)
			if !errors.Is(err, errStartHeld) || len(fake.keys) != 0 {
				t.Errorf("%s on %s: err=%v keys=%v, want refused", key, held.name, err, fake.keys)
			}
		}
		fake := newFakeCodex()
		if err := guardStartKeys(fake, pfmengine.Codex).SendKey(ctx, fakeTarget("cx-1-2-3", "%1"), key); err != nil {
			t.Errorf("%s on a composer: %v", key, err)
		}
		if len(fake.keys) != 1 || fake.keys[0] != "key:"+key {
			t.Errorf("%s on a composer: keys=%v", key, fake.keys)
		}
		fake.dead = true
		if err := guardStartKeys(fake, pfmengine.Codex).SendKey(ctx, fakeTarget("cx-1-2-3", "%1"), key); err == nil ||
			len(fake.keys) != 1 {
			t.Errorf("%s on an unreadable screen: err=%v keys=%v, want refused", key, err, fake.keys)
		}
	}
}

// Run's door passes a Codex startup overlay's one key; the rename's door and an
// OpenCode start pass none.
func TestPressStartupOverlayPassesOnlyRunsCodexDoor(t *testing.T) {
	const update = "  Update now (runs `npm install`)\n› 1. Update now\n  2. Skip\n"
	for _, row := range []struct {
		name, screen string
		engine       pfmengine.ID
		guard        func(pfmcall.Screen, pfmengine.ID) pfmcall.Screen
		keys         string
	}{
		{"a Codex start", update, pfmengine.Codex, guardSpawnKeys, "key:Escape"},
		{"a Codex rename", update, pfmengine.Codex, guardStartKeys, ""},
		{"an OpenCode start", "Connect a provider\n(OpenCode: menu open)", pfmengine.OpenCode, guardSpawnKeys, ""},
	} {
		fake := newFakeCodex()
		fake.held = row.screen
		goesOn := pressStartupOverlay(context.Background(), row.guard(fake, row.engine),
			fakeTarget("cx-1-2-3", "%1"), row.screen, 1, Trace{})
		if got := strings.Join(fake.keys, " "); got != row.keys || goesOn != (row.keys != "") {
			t.Errorf("%s: keys = %q, goes on = %t, want %q", row.name, got, goesOn, row.keys)
		}
	}
}
