package themesync

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// TestHerdrSessionsRestartedNamesAServerBoundSinceItsReload: a session with
// a theme of its own is restarted when its live socket's stamp is not the
// one its theme was reloaded through; a session with no socket, one whose
// stamp matches and a session following the shared theme are not.
func TestHerdrSessionsRestartedNamesAServerBoundSinceItsReload(t *testing.T) {
	h := newHarness(t)
	h.on()
	socket := h.path(".config/herdr/sessions/review/herdr.sock")
	state := h.state()
	state.HerdrSessions = map[string]herdrSessionPick{"review": {Value: "light"}, "gone": {Value: "dark"}}
	restarted := func(what string, want []string) {
		t.Helper()
		got, err := newSession(h.env, stateStore{dir: h.stateDir}, state).herdrSessionsRestarted()
		if err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: restarted %q, %v; want %q (socket %s)", what, got, err, want, socket)
		}
	}
	restarted("no socket yet", nil)
	h.write(".config/herdr/sessions/review/herdr.sock", "")
	h.write(".config/herdr/sessions/notes/herdr.sock", "")
	restarted("a socket bound after the reload", []string{"review"})
	stamp, err := herdrSocketStamp(socket)
	if err != nil || stamp == "" {
		t.Fatalf("herdrSocketStamp(%s) = %q, %v", socket, stamp, err)
	}
	state.HerdrSessions["review"] = herdrSessionPick{Value: "light", Served: stamp}
	restarted("the socket its theme was reloaded through", nil)
	bound := time.Now().Add(time.Hour)
	if err := os.Chtimes(socket, bound, bound); err != nil {
		t.Fatal(err)
	}
	restarted("a server bound since", []string{"review"})
}
