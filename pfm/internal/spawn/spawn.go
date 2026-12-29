// Package spawn holds what pfm does around the start of a chat crosschat starts: backend.go chooses the terminal;
// tmux.go makes a chat server of the tmux server a chat was started in (AdoptServer), types.go, socket.go and seat.go
// its spec, name and seat; herdr.go reserves the seat of the Herdr pane a chat was started in, herdr_place.go files a
// chat under its place's workspace, herdr_workspaces.go lists, creates and relabels those, herdr_focus.go tells
// whether a person looks at one, birth_space.go is the space a new chat inherits, retire.go retires a replaced seat;
// launcher.go, spawn.go, untrusted_folder.go and rename_proof.go rename a running Codex thread; engine_binary.go
// resolves the absolute engine path a seat's recipe holds, herdr_open_place.go tells whether a stored chat opens in
// the pane it is asked from.
package spawn

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/naming"
)

// The Codex rename markers below are read from the codex binary's own strings
// (codex-cli 0.147, re-read against 0.154): the slash command is "rename",
// described as "rename the current thread", and its modal is titled "Name
// thread" or "Rename thread" — its "Type a name and press Enter" hint shows
// only while the field is empty, and a thread that already has a name opens
// the field PRE-FILLED. Codex has no launch flag for a thread name, so this UI
// is the only way to set one — and if a Codex release changes the wording,
// every wait below times out, the chat is reported with a warning, and nothing
// is typed blindly into a composer that would have sent it to the model.
//
// 0.154 also stopped announcing a finished rename ("Session renamed to" is
// gone from the binary), so the screen can no longer prove one. The proof is
// Codex's own session_index.jsonl (UseCodexHomes); the announcement and
// a status line carrying the name stay as the second witness.
const (
	codexRenameCommand = "/rename"
	codexRenameOffered = "rename the current thread"
	codexRenamePrompt  = "Type a name and press Enter"
	codexNameTitle     = "Name thread"
	codexRenameTitle   = "Rename thread"
	codexRenameEmpty   = "Thread name cannot be empty."
	codexRenameDone    = "Session renamed to"

	// modalClearKeys is how many BSpace presses clear the rename field. Codex
	// PRE-FILLS it with the thread's current name, so typing straight into it
	// APPENDS — a retry after a half-finished attempt produced
	// "_KILL probeTIMING TEST" on a live box. Extra backspaces on an empty
	// field are ignored, so over-clearing is free and under-clearing is not.
	modalClearKeys = 80

	// confirmPresses is how many times the modal's Enter is re-sent before the
	// rename is called unconfirmed.
	confirmPresses = 3

	// codexComposer and codexStatus are the two halves of "this chat will
	// receive what I type". BOTH are required, and neither is enough alone:
	//
	//   - "›" starts the composer's input line — but it also marks the
	//     SELECTED ROW of Codex's modals, so a trust dialog matches it. That
	//     false positive is what sent a "/rename" and a first prompt into a
	//     hooks-review modal on a live box.
	//   - the status line's token meter renders only under an idle composer;
	//     every startup overlay observed (hooks review, trust selection)
	//     paints over it.
	//
	// A modal that somehow matched both would still be survivable: Escape is
	// the DECLINE path on each of them ("esc to close", "esc to go back"), and
	// this package never presses `t` or Enter on a screen it has not confirmed.
	codexComposer = "›"
	codexStatus   = "% used"
	codexPrompt   = "› Ask Codex to do anything"

	// startupEscapes bounds how many overlays are dismissed before giving up,
	// so a screen that is simply slow is never escaped forever.
	startupEscapes = 4

	// renameAttempts covers an overlay that appears between the composer and
	// the keystroke: dismiss it and try the whole rename again rather than
	// declaring a Codex that plainly has /rename incapable of it.
	renameAttempts = 3

	// renameClockSlack widens the proof window below the rename's start, so a
	// ledger timestamp truncated or stamped a hair early still counts.
	renameClockSlack = time.Second
)

// composerReady reports whether a capture shows an idle composer.
func composerReady(capture string) bool {
	if !strings.Contains(capture, codexComposer) {
		return false
	}
	if strings.Contains(capture, codexStatus) {
		return true
	}
	// Codex 0.149's default status line no longer includes a context percent.
	// Its empty-composer prompt plus the model/CWD footer is the equivalent
	// two-part proof: startup modals can select a › row, but do not render this
	// prompt followed by the idle footer.
	lines := strings.Split(capture, "\n")
	for index, line := range lines {
		if !strings.HasPrefix(strings.TrimSpace(line), codexPrompt) {
			continue
		}
		for footerIndex := index + 1; footerIndex < len(lines) && footerIndex <= index+4; footerIndex++ {
			footer := strings.TrimSpace(lines[footerIndex])
			if footer != "" && strings.Contains(footer, " · ") &&
				!strings.HasPrefix(footer, codexComposer) {
				return true
			}
		}
	}
	return false
}

// waitForCodexComposer returns once the composer is drawn, dismissing an
// overlay along the way with Escape. A dialog only the person may answer, a
// folder trust question first of all, ends the wait with nothing pressed. The
// key is sent only once the screen has stopped changing, so a slow paint is
// never mistaken for a stuck modal.
func waitForCodexComposer(
	ctx context.Context,
	door pfmcall.Screen,
	target pfmcall.Target,
	timings Timings,
	trace tracer,
) bool {
	deadline := timings.clock().Now().Add(timings.Boot)
	previous := ""
	dismissals := 0
	held := 0
	for {
		capture, err := door.CaptureScreen(ctx, target)
		switch {
		case err == nil && composerReady(capture):
			held++
			if held >= pfmcall.ComposerHoldReads {
				trace.step("composer held %d reads | %s", held, screen(capture))
				return true
			}
		case err == nil:
			// An overlay: dismiss it once the screen has stopped changing, so
			// a half-drawn frame is never mistaken for a stuck modal.
			held = 0
			if codexFolderUntrusted(capture) {
				trace.step("untrusted folder: nothing pressed | %s", screen(capture))
				return false
			}
			trimmed := strings.TrimSpace(capture)
			if trimmed != "" && trimmed == previous && dismissals < startupEscapes {
				if !pressStartupOverlay(ctx, door, target, capture, dismissals+1, trace) {
					return false
				}
				dismissals++
				previous = ""
			} else {
				previous = trimmed
			}
		default:
			held = 0
		}
		if timings.clock().Now().After(deadline) {
			return false
		}
		if err := timings.sleep(ctx, timings.Poll); err != nil {
			return false
		}
	}
}

// nameCodexThread waits for a composer that holds, then renames — retrying the
// pair when an overlay lands between the two. Codex draws its composer before
// its startup modals, so "composer, then modal, then keystroke" is a real
// ordering, not a hypothetical one.
// The blocked return says the composer was never reachable, which is a
// different verdict from "renamed nothing": nothing was typed at all, so the
// caller must not try the prompt either.
//
// A retry is a second /rename into a modal that is now PRE-FILLED with the
// name the first attempt may already have set, so the ledger is asked first:
// a rename it has recorded is done, and one it cannot be asked about is not
// retried blind.
func nameCodexThread(
	ctx context.Context,
	door pfmcall.Screen,
	target pfmcall.Target,
	name string,
	timings Timings,
	trace tracer,
	proof renameProof,
) (named bool, warning string, blocked bool) {
	since := clock.Real.Now().Add(-renameClockSlack)
	for attempt := 0; attempt < renameAttempts; attempt++ {
		if attempt > 0 && proof != nil {
			landed, err := proof(name, since)
			if err != nil {
				return false, unverifiedRename(err), false
			}
			if landed {
				trace.step("rename proven by Codex's session index before retry %d", attempt+1)
				return true, "", false
			}
		}
		trace.step("rename attempt %d/%d", attempt+1, renameAttempts)
		if !waitForCodexComposer(ctx, door, target, timings, trace) {
			return false, "Codex is still holding a startup screen — nothing " +
				"was typed into it, so the chat is unnamed and unprompted; " +
				"attach it and clear the screen by hand", true
		}
		renamed, why, unverifiable := renameCodexThread(ctx, door, target, name, timings, trace, proof, since)
		if renamed {
			return true, "", false
		}
		warning = why
		if unverifiable {
			return false, warning, false
		}
	}
	// The ledger write can trail the last screen poll; ask it once more before
	// calling a chat unnamed.
	if proof != nil {
		if landed, err := proof(name, since); err == nil && landed {
			trace.step("rename proven by Codex's session index after the last attempt")
			return true, "", false
		}
	}
	return false, warning, false
}

// renameCodexThread drives Codex's own rename UI and verifies each step before
// taking the next one. It reports the warning rather than an error: an unnamed
// chat is still a working chat.
//
// unverifiable reports that the rename's outcome could not be established
// either way, which a retry cannot fix.
func renameCodexThread(
	ctx context.Context,
	door pfmcall.Screen,
	target pfmcall.Target,
	name string,
	timings Timings,
	trace tracer,
	proof renameProof,
	since time.Time,
) (renamed bool, warning string, unverifiable bool) {
	if err := door.SendLiteral(ctx, target, codexRenameCommand); err != nil {
		return false, fmt.Sprintf("could not type the rename command: %v", err), false
	}
	trace.step("typed %s", codexRenameCommand)
	if !waitFor(ctx, door, target, codexRenameOffered, timings) {
		capture, _ := door.CaptureScreen(ctx, target)
		trace.step("no /rename offer | %s", screen(capture))
		leftover := clearComposer(ctx, door, target, codexRenameCommand)
		warning := "this Codex build did not offer /rename — the chat is running unnamed"
		if leftover {
			warning += "; its composer may still hold " + codexRenameCommand
		}
		return false, warning, false
	}
	if err := door.SendKey(ctx, target, "Enter"); err != nil {
		return false, fmt.Sprintf("could not open the rename prompt: %v", err), false
	}
	if !awaitRenameModal(ctx, door, target, timings) {
		capture, captureErr := door.CaptureScreen(ctx, target)
		trace.step("no name prompt | %s", screen(capture))
		if codexFolderUntrusted(capture) {
			return false, "Codex has no active thread to rename", true
		}
		_ = door.SendKey(ctx, target, "Escape")
		warning := "Codex never asked for a thread name — the chat is running unnamed" + screenUnread(captureErr)
		return false, warning, false
	}
	for index := 0; index < modalClearKeys; index++ {
		if err := door.SendKey(ctx, target, "BSpace"); err != nil {
			return false, fmt.Sprintf("could not clear the name field: %v", err), false
		}
	}
	if err := door.SendLiteral(ctx, target, name); err != nil {
		return false, fmt.Sprintf("could not type the thread name: %v", err), false
	}
	// Success is PROVEN, never inferred from a modal that merely closed: by
	// Codex's own ledger (0.154 renames silently), or by the transcript's
	// "• Session renamed to X." an older Codex prints.
	//
	// The Enter is re-sent while the modal stands: a TUI reading its input in
	// bursts can drop a confirmation that arrives glued to the text, and one
	// extra Enter on a modal that already closed lands on an empty composer,
	// where it does nothing.
	trace.step("typed the name")
	var proofErr error
	landed := renameLanded(name)
	witnessed := func(capture string) bool {
		if landed(capture) {
			return true
		}
		if proof == nil {
			return false
		}
		recorded, err := proof(name, since)
		proofErr = err
		return recorded
	}
	confirmed := false
	for press := 0; press < confirmPresses && !confirmed; press++ {
		if err := timings.sleep(ctx, timings.Typed); err != nil {
			break
		}
		if err := door.SendKey(ctx, target, "Enter"); err != nil {
			return false, fmt.Sprintf("could not confirm the thread name: %v", err), false
		}
		confirmed = pollCapture(
			ctx,
			door,
			target,
			Timings{Poll: timings.Poll, Step: confirmWait(timings), Clock: timings.Clock},
			witnessed,
		)
		if !confirmed {
			trace.step("confirmation press %d did not take", press+1)
		}
	}
	if !confirmed {
		// Read the reason BEFORE dismissing the prompt: Escape takes the
		// modal — and the refusal printed inside it — off the screen.
		capture, captureErr := door.CaptureScreen(ctx, target)
		warning := "Codex never confirmed the rename — the chat may be unnamed" + screenUnread(captureErr)
		unverifiable := false
		switch {
		case strings.Contains(capture, codexRenameEmpty):
			warning = "Codex refused the name as empty — the chat is running unnamed"
		case proofErr != nil:
			warning, unverifiable = unverifiedRename(proofErr), true
		}
		trace.step("rename unconfirmed: %s | %s", warning, screen(capture))
		_ = door.SendKey(ctx, target, "Escape")
		return false, warning, unverifiable
	}
	trace.step("rename confirmed")
	return true, "", false
}

// renameLanded is the proof a rename took: Codex's own announcement, or the
// status line carrying the new name. The status line is the stronger of the
// two — it is still true a minute later, while an announcement scrolls away.
func renameLanded(name string) func(string) bool {
	return func(capture string) bool {
		return strings.Contains(capture, codexRenameDone) ||
			(composerReady(capture) && strings.Contains(capture, name+" · "))
	}
}

// renameModalOpen recognizes Codex's rename dialog by its empty-field hint or
// by its title. The hint alone missed every dialog opened on a thread that
// already had a name: 0.154 pre-fills the field and hides the hint, leaving
//
//	▌ Rename thread
//	▌ Generating a title suggestion…
//	▌
//	▌ PING_PROBE
//	Press enter to confirm or esc to go back
//
// A title counts only as a whole line — whatever gutter glyph Codex draws
// before it — AND only while no composer is on screen: the dialog paints over
// the composer. Title text anywhere else is transcript, and mistaking it for
// the dialog would clear and type the name into a live composer, which sends it
// to the model as a prompt.
func renameModalOpen(capture string) bool {
	if strings.Contains(capture, codexRenamePrompt) {
		return true
	}
	if composerReady(capture) {
		return false
	}
	for _, line := range strings.Split(capture, "\n") {
		title := strings.TrimLeftFunc(line, func(r rune) bool { return !unicode.IsLetter(r) })
		title = strings.TrimSpace(title)
		if title == codexNameTitle || title == codexRenameTitle {
			return true
		}
	}
	return false
}

// confirmWait bounds one confirmation press, so a dropped Enter costs a
// fraction of the step budget instead of all of it.
func confirmWait(timings Timings) time.Duration {
	wait := timings.Step / confirmPresses
	if wait < timings.Poll*2 {
		wait = timings.Poll * 2
	}
	return wait
}

// clearComposer erases text this package typed but will not submit, so an
// abandoned "/rename" never rides along with the user's first real prompt.
//
// One BSpace per typed rune, not C-u: every composer implements backspace,
// while the kill-line binding belongs to the engine's own line editor and a
// build that ignores it would leave the text sitting there — the exact failure
// this function exists to prevent. It reports whether the text is STILL on
// screen afterwards, because a clear nobody verified is a guess.
func clearComposer(
	ctx context.Context,
	door pfmcall.Screen,
	target pfmcall.Target,
	typed string,
) bool {
	for range []rune(typed) {
		if err := door.SendKey(ctx, target, "BSpace"); err != nil {
			return true
		}
	}
	capture, err := door.CaptureScreen(ctx, target)
	if err != nil {
		return true
	}
	return strings.Contains(capture, typed)
}

func waitFor(
	ctx context.Context,
	door pfmcall.Screen,
	target pfmcall.Target,
	marker string,
	timings Timings,
) bool {
	return pollCapture(ctx, door, target, timings, func(capture string) bool {
		return strings.Contains(capture, marker)
	})
}

func pollCapture(
	ctx context.Context,
	door pfmcall.Screen,
	target pfmcall.Target,
	timings Timings,
	satisfied func(string) bool,
) bool {
	deadline := timings.clock().Now().Add(timings.Step)
	for {
		capture, err := door.CaptureScreen(ctx, target)
		if err == nil && satisfied(capture) {
			return true
		}
		if timings.clock().Now().After(deadline) {
			return false
		}
		if err := timings.sleep(ctx, timings.Poll); err != nil {
			return false
		}
	}
}

// WindowName reduces a chat name to something tmux can carry as a window name:
// no colons or control characters (both break a target spec), one line, and
// short enough to stay readable in a status bar.
func WindowName(name string) string {
	var builder strings.Builder
	for _, character := range name {
		switch {
		case character == ':' || character == '.':
			builder.WriteByte('-')
		case character < ' ' || character == 0x7f:
			builder.WriteByte(' ')
		default:
			builder.WriteRune(character)
		}
	}
	cleaned := strings.Join(strings.Fields(builder.String()), " ")
	if cleaned == "" {
		return naming.PlaceholderWindow
	}
	return naming.ClipRunes(cleaned, 40)
}
