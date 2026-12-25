package reload

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// TestRunHerdrJudgesAFollowUpHerdrProvedNoTurnFor: Herdr's acknowledgement is
// no turn. A follow-up still in the composer is reported unsent and one copy
// of it is kept: stored for the chat's first prompt, or left where it stands.
func TestRunHerdrJudgesAFollowUpHerdrProvedNoTurnFor(t *testing.T) {
	const then = "resume the port"
	for _, row := range []struct {
		name string
		// screen is what the pane shows once Herdr acknowledged the prompt.
		screen, want, left string
		// late is what the pane shows 20 ms after its first read past that.
		late   string
		stored bool
		// took is how long the reload waited, where the row pins it.
		took time.Duration
	}{
		{
			// 50 ms of the call lock, 75 of the composer hold, 500 of its turn proof, one look of 25.
			name: "its turn shows late", screen: "❯ ", late: "> " + then + "\n⏺ done\n────────\n❯ \n────────",
			left: "> " + then + "\n⏺ done\n────────\n❯ \n────────", took: 650 * time.Millisecond,
		},
		{
			name: "it sits in the composer", screen: "❯ " + then, left: "❯ ", stored: true,
			want: "; it was taken back out of the composer",
		},
		{
			name: "it sits beside a draft", screen: "❯ x" + then, left: "❯ x" + then,
			want: "; it is still in the composer, unsent: press Enter there to send it",
		},
		{
			name: "it is nowhere", screen: "❯ ", left: "❯ ", stored: true,
			want: "; the composer does not show it: should it appear, delete it or the saved copy",
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newReloadHerdrFixture(t)
			f.request.Then, f.mode, f.afterPrompt = then, "prompt-idle", row.screen
			fake := f.options.Clock.(*clock.Fake)
			var asked time.Time
			var serve func()
			serve = func() {
				f.onRead = serve
				switch {
				case row.late == "" || f.prompted == "":
				case asked.IsZero():
					asked = fake.Now()
				case fake.Now().Sub(asked) >= 20*time.Millisecond:
					f.text = row.late
				}
			}
			f.onRead = serve
			var stderr strings.Builder
			_, err := runHerdrOnFake(t, context.Background(), f.request, f.options, &stderr)
			if row.want == "" && err != nil || row.want != "" &&
				(err == nil || !strings.HasPrefix(err.Error(), "native reload --then unconfirmed: ") ||
					!strings.HasSuffix(err.Error(), row.want)) {
				t.Fatalf("RunHerdr error = %v, want it to end %q", err, row.want)
			}
			if took := fake.Now().Sub(time.Unix(0, 0)); row.took != 0 && took != row.took {
				t.Fatalf("the reload waited %v, want %v", took, row.took)
			}
			_, statErr := os.Stat(ThenBackstopPath(f.options.SIDDir, f.seat.SeatID))
			if stored := statErr == nil; stored != row.stored || statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("stored copy present = %t (%v), want %t", stored, statErr, row.stored)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.text != row.left || countKey(f.keys, "Enter") != 1 {
				t.Fatalf("pane %q keys %q, want %q and the one Enter on /exit", f.text, f.keys, row.left)
			}
		})
	}
}

// TestRunHerdrSavesAFollowUpACodexChatNeverGot: only a Claude chat's first
// prompt takes a stored copy, so a Codex one's is saved to a file.
func TestRunHerdrSavesAFollowUpACodexChatNeverGot(t *testing.T) {
	for name, unsaved := range map[string]bool{"saved": false, "no file to save it in": true} {
		t.Run(name, func(t *testing.T) { codexFollowUpNeverGot(t, unsaved) })
	}
}

func codexFollowUpNeverGot(t *testing.T, unsaved bool) {
	t.Helper()
	f := newReloadHerdrFixture(t)
	f.request.Engine, f.request.Then = pfmengine.Codex, "resume the port"
	f.request.CodexHome = filepath.Join(f.request.Home, "account-two")
	f.request.CodexBinary = filepath.Join(f.request.Home, pfmengine.MustLookup(pfmengine.Codex).Binary)
	f.request.Machine.Version = pfmconfig.Version
	f.request.Machine.Codex = pfmconfig.CodexPrefs{Binary: f.request.CodexBinary}
	f.request.Machine.CodexAccounts = []pfmconfig.CodexAccount{{ID: 2, Home: f.request.CodexHome}}
	f.request.AccountIDs = []int{2}
	f.seat.Engine, f.text = string(pfmengine.Codex), f.composer()
	f.old.Binary, f.old.Args = f.request.CodexBinary, []string{"resume", f.request.SessionID}
	if err := errors.Join(
		f.db.PutSeat(context.Background(), f.seat), f.db.WriteSeatRun(f.seat.SeatID, f.old),
	); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.options.SIDDir, "reload-herdr-"+f.seat.SeatID+".then-failed")
	if unsaved {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// The fixture answers no pane.send_input: the paste is refused.
	var stderr strings.Builder
	_, err := runHerdrOnFake(t, context.Background(), f.request, f.options, &stderr)
	if unsaved {
		// The one copy left is the one the error carries.
		if err == nil || !strings.Contains(err.Error(), `save the --then message "resume the port": `) {
			t.Fatalf("RunHerdr error = %v, want the unsaved follow-up in it", err)
		}
		return
	}
	if err == nil || !strings.HasSuffix(err.Error(), "; the message is saved in "+path) {
		t.Fatalf("RunHerdr error = %v, want the saved copy in %s named", err, path)
	}
	if saved, readErr := os.ReadFile(path); readErr != nil || string(saved) != "resume the port\n" {
		t.Fatalf("%s = %q (%v), want the follow-up", path, saved, readErr)
	}
}

// TestRunHerdrWaitsForNoFixedPauseAfterTheExit: past the quiet second before
// /exit, the reload waits for the reborn chat's first ready frame, then for the
// call lock's settle and the composer hold's three short looks.
func TestRunHerdrWaitsForNoFixedPauseAfterTheExit(t *testing.T) {
	f := newReloadHerdrFixture(t)
	fake := clock.NewFake(time.Unix(0, 0))
	f.options.Clock, f.options.Poll, f.request.Then = fake, time.Second, "resume the port"
	f.onExit = func() {
		f.text = rebornShell
		f.onRead = func() { f.onRead = func() { f.onRead = func() { f.text = "❯ " } } }
	}
	var stderr strings.Builder
	_, err := runHerdrOnFake(t, context.Background(), f.request, f.options, &stderr)
	if err != nil || f.prompted != f.request.Then {
		t.Fatalf("RunHerdr error = %v prompted = %q", err, f.prompted)
	}
	if got, want := fake.Now().Sub(time.Unix(0, 0)), 1525*time.Millisecond; got != want {
		t.Fatalf("fake clock %v past its start, want %v (1s idle check, two looks 200ms apart, "+
			"the call lock's 50ms, three looks of 25ms)", got, want)
	}
}
