package reload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
)

// TestRunHerdrClearsAnUnrenderedExit: a typed /exit the Herdr composer never
// shows is backspaced back out — the clean-up the tmux worker runs, through the
// same step — and no Enter is pressed on it.
func TestRunHerdrClearsAnUnrenderedExit(t *testing.T) {
	f := newReloadHerdrFixture(t)
	f.mode = "exit-unrendered"
	_, err := runHerdrOnFake(t, context.Background(), f.request, f.options, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "refusing blind Enter") {
		t.Fatalf("RunHerdr error = %v, want the blind-Enter refusal", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	backspaces := 0
	for _, key := range f.keys {
		switch key {
		case "backspace":
			backspaces++
		case "Enter":
			t.Fatalf("Enter pressed on a /exit that never rendered: keys=%v", f.keys)
		}
	}
	if backspaces != len("/exit") {
		t.Fatalf("keys = %v, want %d backspaces taking the typed /exit back out", f.keys, len("/exit"))
	}
}

// The Herdr worker answers the exit dialog as the tmux one does: a sub-agent
// refuses the reload — Esc, never Enter, on the dialog, the seat's recipe and
// pending flag restored and its stored --then dropped — unless --force.
func TestRunHerdrAnswersTheBackgroundWorkExitDialog(t *testing.T) {
	const want = "reload REFUSED — exiting would stop running work: subagent · map the seams — the chat is left " +
		"running; reload again once it finishes, or type /pfm:reload --force in it to stop it; the --then prompt was discarded, not sent" +
		"\ndid not confirm the exit dialog; dismissed it (Esc)"
	for _, force := range []bool{false, true} {
		t.Run(fmt.Sprintf("force=%t", force), func(t *testing.T) {
			f := newReloadHerdrFixture(t)
			f.dialog = exitDialogWith("subagent · map the seams")
			f.request.Force, f.request.Then = force, "resume the port"
			result, err := runHerdrOnFake(t, context.Background(), f.request, f.options, io.Discard)
			f.mu.Lock()
			defer f.mu.Unlock()
			if force {
				if err != nil || result.Account != 2 || countKey(f.keys, "Enter") != 2 || f.prompted != f.request.Then {
					t.Fatalf("--force: result=%+v err=%v keys=%v prompted=%q, want account 2, the dialog confirmed, "+
						"the --then typed", result, err, f.keys, f.prompted)
				}
				f.assertLaunchRecorded(true)
				return
			}
			if err == nil || err.Error() != want {
				t.Fatalf("RunHerdr error=%v\nwant %s", err, want)
			}
			if countKey(f.keys, "Enter") != 1 || countKey(f.keys, "Escape") != 1 || f.submitted || f.prompted != "" {
				t.Fatalf("keys=%v submitted=%t prompted=%q, want one submit Enter, one Esc, the chat running, "+
					"nothing prompted", f.keys, f.submitted, f.prompted)
			}
			current, found, readErr := f.db.Seat(context.Background(), f.seat.SeatID)
			run, runErr := f.db.ReadSeatRun(f.seat.SeatID)
			if readErr != nil || runErr != nil || !found || current.ReloadPending || !reflect.DeepEqual(run, f.old) {
				t.Fatalf("seat=%+v run=%+v errs=%v %v, want pending cleared and the old recipe %+v",
					current, run, readErr, runErr, f.old)
			}
			_, statErr := os.Stat(ThenBackstopPath(f.options.SIDDir, f.seat.SeatID))
			if !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("stored --then after the refusal: stat err=%v, want it removed", statErr)
			}
			f.assertLaunchRecorded(false)
		})
	}
}
