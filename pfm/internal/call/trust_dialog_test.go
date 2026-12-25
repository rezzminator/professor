package call

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// trustDialogCapture is Claude Code's folder-trust dialog; its default row is
// "No, exit", so any key pressed on it can end the chat.
const trustDialogCapture = " Accessing workspace:\n\n /work/alpha\n\n" +
	" Quick safety check: Is this a project you created or one you trust?\n\n" +
	" ❯ 1. Yes, I trust this folder\n   2. No, exit\n\n Enter to confirm · Esc to cancel\n"

// trustDialogCaptures is the dialog in both of Claude Code's wordings, the
// newer one also with its cursor moved to the confirm row.
func trustDialogCaptures(t *testing.T) []string {
	t.Helper()
	body, err := os.ReadFile("../engine/testdata/claude-trust-repository.txt")
	if err != nil {
		t.Fatal(err)
	}
	cursorOnYes := strings.NewReplacer(
		"❯ No, exit", "  No, exit",
		"  Yes, I trust this repository", "❯ Yes, I trust this repository",
	).Replace(string(body))
	return []string{trustDialogCapture, string(body), cursorOnYes}
}

func TestCallRefusesByNameAtTheClaudeFolderTrustDialog(t *testing.T) {
	for _, capture := range trustDialogCaptures(t) {
		fake := &fakeTmux{capture: capture, submitOnEnter: true}
		engine := newTestEngine(t, "cc-trust-dialog", fake)
		result, err := engine.Call(context.Background(), Request{Target: "chat", Message: "steer after the gate"})
		if err != nil {
			t.Fatal(err)
		}
		if result.Code != CodeUndelivered ||
			result.Message != "ABORT: \"%1\" is held at Claude Code's folder-trust dialog; nothing was typed or pressed (attach it and choose the \"Yes, I trust …\" option yourself)" {
			t.Fatalf("the trust dialog must be refused by name: result=%+v", result)
		}
		if len(fake.literals) != 0 || len(fake.keys) != 0 {
			t.Fatalf("nothing may be typed or pressed at the dialog: literals=%q keys=%q", fake.literals, fake.keys)
		}
	}
}

func TestRescueLaunchPromptPressesNothingAtTheClaudeFolderTrustDialog(t *testing.T) {
	for _, capture := range trustDialogCaptures(t) {
		fake := &fakeTmux{capture: capture}
		outcome, _, err := RescueLaunchPrompt(
			context.Background(),
			fake,
			pfmengine.Claude,
			"/tmp/jail/cc-trust",
			"%1",
			newSteppingClock(),
			time.Millisecond,
		)
		if err != nil || outcome != RescueTrustHeld {
			t.Fatalf("outcome=%v err=%v, want RescueTrustHeld", outcome, err)
		}
		if len(fake.keys) != 0 || len(fake.literals) != 0 {
			t.Fatalf("the dialog was sent keys=%q literals=%q", fake.keys, fake.literals)
		}
	}
}

func TestRescueLaunchPromptDismissesThenSubmitsOnAnOrdinaryPane(t *testing.T) {
	for _, tc := range []struct {
		engine  pfmengine.ID
		capture string
	}{
		{pfmengine.Claude, "claude\n❯ the unsent prompt"},
		{pfmengine.Codex, "codex\n› the unsent prompt\n  gpt · ~/work\n"},
		{pfmengine.OpenCode, "the unsent prompt"},
	} {
		fake := &fakeTmux{capture: tc.capture}
		outcome, _, err := RescueLaunchPrompt(
			context.Background(), fake, tc.engine, "/tmp/jail/cc-rescue", "%1", newSteppingClock(), time.Millisecond,
		)
		if err != nil || outcome != RescueKeysPressed {
			t.Fatalf("%s: outcome=%v err=%v, want RescueKeysPressed", tc.engine, outcome, err)
		}
		if got := strings.Join(fake.keys, ","); got != "Escape,Enter" {
			t.Fatalf("%s: keys = %q, want Escape,Enter", tc.engine, got)
		}
	}
}

func TestRescueLaunchPromptPressesNothingOnAHeldStart(t *testing.T) {
	for _, tc := range []struct {
		engine pfmengine.ID
		screen string
		dialog string
	}{
		{pfmengine.Codex, "Hooks need review\n› 1. Review hooks\n  2. Skip\n", "Codex's hooks review"},
		{pfmengine.Codex, "Trust this folder?\n› 1. Trust\n  2. Back\n", "Codex's folder-trust dialog"},
		{
			pfmengine.Codex, "Do you trust the contents of this directory?\n› 1. Yes\n  2. No\n",
			"Codex's folder-trust dialog",
		},
		{pfmengine.Codex, "  Update now\n› 1. Update now\n  2. Skip\n", "Codex's update prompt"},
		{pfmengine.Codex, codexSignIn + "\n> 1. Sign in\n", "Codex's sign-in screen"},
		{
			pfmengine.Codex, "› 1. Red\n  2. Blue\n  enter continue · esc back\n",
			`an unnamed Codex dialog ("› 1. Red")`,
		},
		{pfmengine.OpenCode, "Connect a provider\n" + openCodeMenuRow, "OpenCode's provider sign-in"},
		{pfmengine.OpenCode, "  Pick\n" + openCodeMenuRow, "an unnamed OpenCode dialog"},
	} {
		fake := &fakeTmux{capture: tc.screen}
		outcome, hold, err := RescueLaunchPrompt(
			context.Background(), fake, tc.engine, "/tmp/jail/cx-held", "%1", newSteppingClock(), time.Millisecond,
		)
		if err != nil || outcome != RescueStartHeld || hold.Dialog != tc.dialog {
			t.Errorf("%s: outcome=%v hold=%+v err=%v, want RescueStartHeld", tc.dialog, outcome, hold, err)
		}
		if len(fake.keys) != 0 || len(fake.literals) != 0 {
			t.Errorf("%s was sent keys=%q literals=%q", tc.dialog, fake.keys, fake.literals)
		}
	}
}

func TestRescueLaunchPromptPressesNothingOnAPaneItCannotRead(t *testing.T) {
	fake := &fakeTmux{dead: true}
	outcome, _, err := RescueLaunchPrompt(
		context.Background(), fake, pfmengine.Claude, "/tmp/jail/cc-dead", "%1", newSteppingClock(), time.Millisecond,
	)
	if err == nil || outcome != RescueNotSent {
		t.Fatalf("outcome=%v err=%v, want RescueNotSent and the read error", outcome, err)
	}
	if len(fake.keys) != 0 {
		t.Fatalf("keys sent to an unreadable pane: %q", fake.keys)
	}
}
