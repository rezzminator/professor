package spawn

import (
	"context"
	"os"
	"strings"
	"testing"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
)

// trustDialogScreen is Claude Code's folder-trust dialog as it draws on a
// fresh folder: its default row is "No, exit", so an Enter or Escape sent to
// it ends the chat.
const trustDialogScreen = " Accessing workspace:\n\n /work/alpha\n\n" +
	" Quick safety check: Is this a project you created or one you trust?\n\n" +
	" ❯ 1. Yes, I trust this folder\n   2. No, exit\n\n Enter to confirm · Esc to cancel\n"

// trustPane is a Claude pane stuck on the folder-trust dialog.
type trustPane struct {
	*fakeCodex
	screen string
}

func (pane trustPane) Pane(socket, target string) (pfmcall.Screen, pfmcall.Target, error) {
	return pane, fakeTarget(socket, target), nil
}

func (pane trustPane) CaptureScreen(context.Context, pfmcall.Target) (string, error) {
	if pane.screen != "" {
		return pane.screen, nil
	}
	return trustDialogScreen, nil
}

// onConfirmRow is the repository dialog with its cursor moved off "No, exit".
func onConfirmRow(screen string) string {
	return strings.NewReplacer(
		"❯ No, exit", "  No, exit",
		"  Yes, I trust this repository", "❯ Yes, I trust this repository",
	).Replace(screen)
}

func TestRunHoldsAtTheClaudeFolderTrustDialogWithoutAKey(t *testing.T) {
	body, err := os.ReadFile("../engine/testdata/claude-trust-repository.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, screen := range []string{trustDialogScreen, string(body), onConfirmRow(string(body))} {
		pane := trustPane{fakeCodex: newFakeCodex(), screen: screen}
		result, err := Run(context.Background(), pane, Request{
			Engine:  "cc",
			Name:    "worker",
			Socket:  "cc-1-2-3",
			CWD:     "/work/alpha",
			Run:     "claude --name worker",
			Prompt:  "audit the firewall",
			Timings: testTimings(),
		})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if !result.TrustHeld {
			t.Fatalf("result = %#v, want TrustHeld", result)
		}
		if len(pane.keys) != 0 {
			t.Fatalf("keys sent to the trust dialog: %v", pane.keys)
		}
		if result.Prompted || strings.Join(result.Warnings, "") != "" {
			t.Fatalf("result = %#v, want nothing prompted and no warning", result)
		}
	}
}

func TestTrustRefusalNamesTheDialogTheFolderAndTheAttachLine(t *testing.T) {
	result := Result{Socket: "cc-1-2-3", Session: "cc-1-2-3"}
	for directory, want := range map[string]string{"/work/alpha": "worker is held at Claude Code's folder-trust dialog for /work/alpha — pfm pressed nothing (Enter there selects \"No, exit\"); trust the folder yourself: tmux -L cc-1-2-3 attach -t cc-1-2-3, choose the \"Yes, I trust …\" option", "": "worker is held at Claude Code's folder-trust dialog — pfm pressed nothing (Enter there selects \"No, exit\"); trust the folder yourself: tmux -L cc-1-2-3 attach -t cc-1-2-3, choose the \"Yes, I trust …\" option"} {
		if got := result.TrustRefusal("worker", directory); got != want {
			t.Errorf("TrustRefusal(%q) = %q, want %q", directory, got, want)
		}
	}
}

// TestWaitForComposerNeverAnswersTheClaudeFolderTrustDialog is the composer
// wait before the first prompt meeting Claude Code's folder-trust dialog
// after boot: its default row is "No, exit", so Enter or Escape ends the
// chat, and the key that clears it trusts a folder the human never chose — the
// wait gives up with nothing pressed, however long the dialog holds still.
func TestWaitForComposerNeverAnswersTheClaudeFolderTrustDialog(t *testing.T) {
	t.Setenv("TMUX_TMPDIR", t.TempDir())
	body, err := os.ReadFile("../engine/testdata/claude-trust-unnumbered.txt")
	if err != nil {
		t.Fatal(err)
	}
	repository, err := os.ReadFile("../engine/testdata/claude-trust-repository.txt")
	if err != nil {
		t.Fatal(err)
	}
	screens := []string{trustDialogScreen, string(body), string(repository), onConfirmRow(string(repository))}
	for _, screen := range screens {
		for _, readyValue := range []bool{false, true} {
			pane := trustPane{fakeCodex: newFakeCodex(), screen: screen}
			ready := waitForComposer(
				context.Background(), pane, fakeTarget("cc-1-2-3", "cc-1-2-3"), testTimings(), tracer{},
				func(string) bool { return readyValue },
			)
			if ready {
				t.Errorf("waitForComposer accepted trust dialog with readiness=%v: %q", readyValue, screen)
			}
			if len(pane.keys) != 0 {
				t.Errorf("keys sent to the folder-trust dialog: %v", pane.keys)
			}
		}
	}
}
