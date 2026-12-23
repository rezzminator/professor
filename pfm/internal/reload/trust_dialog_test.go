package reload

import (
	"context"
	"io"
	"testing"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// trustDialogScreen is Claude Code's folder-trust dialog; its default row is
// "No, exit", so an Enter pressed on it exits the chat.
const trustDialogScreen = " Accessing workspace:\n\n /work/alpha\n\n" +
	" Quick safety check: Is this a project you created or one you trust?\n\n" +
	" ❯ 1. Yes, I trust this folder\n   2. No, exit\n\n Enter to confirm · Esc to cancel\n"

// trustDialogTmux is a reborn pane that came up on the folder-trust dialog and
// records every key sent to it.
type trustDialogTmux struct {
	fakeReloadTmux
	screen string
	keys   []string
}

func (tmux *trustDialogTmux) CaptureScreen(context.Context, pfmcall.Target) (string, error) {
	return tmux.screen, nil
}

func (tmux *trustDialogTmux) SendKey(_ context.Context, _ pfmcall.Target, key string) error {
	tmux.keys = append(tmux.keys, key)
	return nil
}

func TestDeliverThenRefusesTheClaudeFolderTrustDialogWithoutAKey(t *testing.T) {
	// The newer wording of a git repository; the jail leaves the package
	// directory, so it is spelled here rather than read from engine/testdata.
	const repositoryScreen = " Trust this repository?\n\n /work/alpha\n\n" +
		" ❯ No, exit\n   Yes, I trust this repository\n\n enter to confirm · esc to cancel\n"
	for _, screen := range []string{trustDialogScreen, repositoryScreen} {
		tmux := &trustDialogTmux{screen: screen}
		err := deliverThenOnFake(t,
			context.Background(),
			Request{
				Engine: pfmengine.Claude, SocketPath: "/tmp/tmux-1000/probe-trust", Pane: "%7",
				Then: "continue the task",
			},
			Options{ThenTries: 2},
			tmux,
			fakeReloadProc{},
			io.Discard,
		)
		if err == nil ||
			err.Error() != "reload --then: pane %7 is held at Claude Code's folder-trust dialog; pfm pressed nothing (Enter there selects \"No, exit\"); attach it and choose the \"Yes, I trust …\" option" {
			t.Fatalf("deliverThen error = %v, want it to name the folder-trust dialog", err)
		}
		if len(tmux.keys) != 0 {
			t.Fatalf("keys sent to the trust dialog: %v", tmux.keys)
		}
	}
}
