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
//     is not, which is how a chat was reported started with its first prompt
//     still queued. pfm answers it as it answers the older trust dialog
//     (codexTrustYes): "Trust and continue", chosen by the option key the
//     dialog numbers it with, never Escape. A dialog still standing after
//     that is a folder Codex will not trust, and the spawn fails on it.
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

// codexFolderTrustKey returns the option key of the "Trust and continue" row
// of 0.159's trust dialog — "1" for "› 1. Trust and continue" — or "" when the
// capture shows no such dialog. The row counts only under the dialog's title,
// with or without the selection glyph before it.
func codexFolderTrustKey(capture string) string {
	asked, key := false, ""
	for _, line := range strings.Split(capture, "\n") {
		row := strings.TrimSpace(line)
		if strings.HasPrefix(row, codexFolderTrustTitle) {
			asked = true
			continue
		}
		option := strings.TrimSpace(strings.TrimPrefix(row, codexComposer))
		number, label, found := strings.Cut(option, ". ")
		if found && label == codexFolderTrustYes && len(number) == 1 && unicode.IsDigit(rune(number[0])) {
			key = number
		}
	}
	if !asked {
		return ""
	}
	return key
}

// startupOverlayKey is the key that clears a startup overlay: each trust
// dialog's affirmative choice, Escape for everything else.
func startupOverlayKey(capture string) string {
	if key := codexFolderTrustKey(capture); key != "" {
		return key
	}
	if strings.Contains(capture, codexTrustQuestion) && strings.Contains(capture, codexTrustYes) {
		return "Enter"
	}
	return "Escape"
}

// errStartHeld is startKeyGuard's refusal to press a key.
var errStartHeld = errors.New("the chat's start is held by a dialog only the person may answer")

// startKeyGuard is the screen door of a Codex or OpenCode start and rename:
// before any key but BSpace it reads the screen, and presses nothing on a held
// start (pfmcall.StartHoldShown) or on a screen it cannot read. The one key
// that passes it is pressStartupOverlay's, on a door that dismissesOverlays.
type startKeyGuard struct {
	pfmcall.Screen
	engine            pfmengine.ID
	dismissesOverlays bool
}

// A door already guarded keeps its guard: Run's Codex rename goes through
// RenameCodex, which guards its door again.
func guardStartKeys(door pfmcall.Screen, engine pfmengine.ID) pfmcall.Screen {
	if _, guarded := door.(startKeyGuard); guarded {
		return door
	}
	if engine != pfmengine.Codex && engine != pfmengine.OpenCode {
		return door
	}
	return startKeyGuard{Screen: door, engine: engine}
}

// guardSpawnKeys is the guard Run puts on its pane: a Codex start also
// dismisses its startup overlays.
func guardSpawnKeys(door pfmcall.Screen, engine pfmengine.ID) pfmcall.Screen {
	if engine == pfmengine.Codex {
		return startKeyGuard{Screen: door, engine: engine, dismissesOverlays: true}
	}
	return guardStartKeys(door, engine)
}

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
	if guard, ok := door.(startKeyGuard); ok && guard.dismissesOverlays {
		door = guard.Screen
	}
	key := startupOverlayKey(capture)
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
		if hold, held := pfmcall.StartHoldShown(guard.engine, capture); held {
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

// untrustedFolderGuard is the spawn path's check that a Codex chat has a
// thread: run after the rename and after the first prompt, the two doors whose
// keystrokes Codex answers with codexNoThread. A screen that cannot be read is
// a warning that the thread is unverified, never "it has a thread" and never a
// failed spawn of a chat that is running; only cancellation is an error.
func untrustedFolderGuard(
	ctx context.Context,
	door pfmcall.Screen,
	request Request,
	target pfmcall.Target,
) (warning string, err error) {
	if request.Engine != pfmengine.Codex {
		return "", nil
	}
	capture, err := door.CaptureScreen(ctx, target)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", fmt.Errorf("read the Codex chat on socket %s: %w", request.Socket, ctxErr)
		}
		return fmt.Sprintf(
			"could not read the Codex chat on socket %s to confirm it started a thread: %v; the chat is running, unverified",
			request.Socket,
			err,
		), nil
	}
	if !codexFolderUntrusted(capture) {
		return "", nil
	}
	return "", fmt.Errorf(
		"the folder %s is untrusted, so Codex has no active thread: it "+
			"answers %q and the first prompt only queues; trust the folder by "+
			"running codex there yourself, then start the chat again (the "+
			"thread-less chat is still at tmux -L %s attach -t %s)",
		request.CWD,
		codexNoThread,
		request.Socket,
		target.Pane,
	)
}
