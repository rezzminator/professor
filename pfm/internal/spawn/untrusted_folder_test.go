package spawn

import (
	"context"
	"errors"
	"testing"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
)

// untrustedCodex is fakeCodex in a folder it does not trust, as a live 0.159.0
// pane played it: the folder-trust dialog (its option key "1" trusts the
// folder; Escape leads on to a Read Only composer with no thread), and a
// composer that answers /rename with codexNoThread.
type untrustedCodex struct {
	*fakeCodex

	trustAsked bool
	noThread   bool
	noticed    bool
}

const untrustedDialog = "  Folder access\n  /work/alpha\n" +
	"  Trust this folder? Codex can read, edit, and run files here, subject to your permission settings.\n" +
	"› 1. Trust and continue\n  2. Back to Agent Command Center\n  enter continue · esc back\n"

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

// codexHeldStarts are dialogs holding a fresh chat, one screen each, with the
// key that would clear each: none for sign-in.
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

// The rename's screen door reads before every key but BSpace: a dialog that
// arrives mid-rename gets neither Enter nor Escape.
func TestStartKeyGuardPressesNothingOnAHeldStart(t *testing.T) {
	ctx := context.Background()
	for _, key := range []string{"Enter", "Escape", "1"} {
		for _, held := range codexHeldStarts {
			fake := newFakeCodex()
			fake.held = held.screen
			err := (startKeyGuard{fake}).SendKey(ctx, fakeTarget("cx-1-2-3", "%1"), key)
			if !errors.Is(err, errStartHeld) || len(fake.keys) != 0 {
				t.Errorf("%s on %s: err=%v keys=%v, want refused", key, held.name, err, fake.keys)
			}
		}
		fake := newFakeCodex()
		if err := (startKeyGuard{fake}).SendKey(ctx, fakeTarget("cx-1-2-3", "%1"), key); err != nil {
			t.Errorf("%s on a composer: %v", key, err)
		}
		if len(fake.keys) != 1 || fake.keys[0] != "key:"+key {
			t.Errorf("%s on a composer: keys=%v", key, fake.keys)
		}
		fake.dead = true
		if err := (startKeyGuard{fake}).SendKey(ctx, fakeTarget("cx-1-2-3", "%1"), key); err == nil ||
			len(fake.keys) != 1 {
			t.Errorf("%s on an unreadable screen: err=%v keys=%v, want refused", key, err, fake.keys)
		}
	}
}
