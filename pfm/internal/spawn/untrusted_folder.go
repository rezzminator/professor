package spawn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// A Codex started in a folder it does not trust has no thread. The markers are
// read from the codex binary's own strings (0.152.1, 0.153.4) and from a live
// 0.159.0 pane:
//
//   - codexNoThread is what Codex answers a thread command (/rename) with when
//     no thread exists; a prompt typed there only queues.
//   - codexFolderTrustTitle and codexFolderTrustYes are 0.159's trust dialog.
//     Its Escape is "Back to Agent Command Center", and a second Escape lands
//     on a Read Only composer with no thread — a screen that looks ready and
//     is not. startKeyGuard presses nothing there: trusting a folder is the person's call.
const (
	codexNoThread         = "No active thread is available."
	codexFolderTrustTitle = "Trust this folder?"
	codexFolderTrustYes   = "Trust and continue"
)

// codexFolderUntrusted reports whether a capture shows that Codex is running —
// or about to run — without a thread because its folder is untrusted. Each
// marker counts only as a whole line, whatever glyph Codex draws before it, and
// never on the composer's own row: a prompt that merely quotes the notice is
// not the notice.
func codexFolderUntrusted(capture string) bool {
	trustAsked, trustOffered := false, false
	for _, line := range strings.Split(capture, "\n") {
		row := strings.TrimSpace(line)
		if strings.HasPrefix(row, codexComposer+" ") && !strings.Contains(row, codexFolderTrustYes) {
			continue
		}
		body := strings.TrimLeftFunc(row, func(r rune) bool { return !unicode.IsLetter(r) })
		switch {
		case body == codexNoThread:
			return true
		case strings.HasPrefix(row, codexFolderTrustTitle):
			trustAsked = true
		case body == codexFolderTrustYes:
			trustOffered = true
		}
	}
	return trustAsked && trustOffered
}

// errStartHeld is startKeyGuard's refusal to press a key.
var errStartHeld = errors.New("the chat's start is held by a dialog only the person may answer")

// startKeyGuard is the screen door of a Codex rename: before any key but BSpace
// it reads the screen, and presses nothing on a held start
// (pfmcall.StartHoldShown) or on a screen it cannot read.
type startKeyGuard struct{ pfmcall.Screen }

// pressStartupOverlay presses the one key that clears a startup overlay that
// has stopped changing, and reports whether the wait goes on. The sign-in
// screen gets no key.
func pressStartupOverlay(
	ctx context.Context,
	door pfmcall.Screen,
	target pfmcall.Target,
	capture string,
	dismissal int,
	trace tracer,
) bool {
	if pfmcall.CodexSignInShown(capture) {
		trace.step("held at the sign-in screen: nothing pressed | %s", screen(capture))
		return false
	}
	const key = "Escape" // a trust dialog, which Escape leaves without a thread, is held by the guard
	trace.step("overlay %d dismissed with %s | %s", dismissal, key, screen(capture))
	if err := door.SendKey(ctx, target, key); err != nil {
		trace.step("overlay key %s: %v | %s", key, err, screen(capture))
		return !errors.Is(err, errStartHeld)
	}
	return true
}

func (guard startKeyGuard) SendKey(ctx context.Context, target pfmcall.Target, key string) error {
	// BSpace only erases pfm's own text, in bursts too long to read before each.
	if key != "BSpace" {
		capture, err := guard.CaptureScreen(ctx, target)
		if err != nil {
			return fmt.Errorf("read the screen before pressing %s: %w", key, err)
		}
		if hold, held := pfmcall.StartHoldShown(pfmengine.Codex, capture); held {
			return fmt.Errorf("%w: %s; %s not pressed", errStartHeld, hold.Dialog, key)
		}
	}
	return guard.Screen.SendKey(ctx, target, key)
}

// awaitRenameModal waits for Codex's rename dialog and reports whether it
// opened. Codex saying it has no thread ends the wait at once, as a dialog
// that did not open, instead of waiting out the step budget.
func awaitRenameModal(
	ctx context.Context,
	door pfmcall.Screen,
	target pfmcall.Target,
	timings Timings,
) bool {
	opened := false
	pollCapture(ctx, door, target, timings, func(capture string) bool {
		opened = renameModalOpen(capture)
		return opened || codexFolderUntrusted(capture)
	})
	return opened
}
