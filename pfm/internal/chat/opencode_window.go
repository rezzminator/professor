package chat

import (
	"cmp"
	"fmt"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// HandStarted reports an OpenCode or omp chat in a Herdr window the user opened
// by hand: no seat stands behind it, so its pane is all pfm knows of it.
func HandStarted(chat headless.Chat) bool {
	return chat.Backend == spawn.BackendHerdr && chat.SeatID == "" && chat.Pane != "" &&
		(chat.Engine == pfmengine.OpenCode || chat.Engine == pfmengine.OMP)
}

// refuseHandStarted refuses to do verb to a chat in the user's own window: with
// no seat, pfm can neither prove what it would stop nor start it again.
func refuseHandStarted(chat headless.Chat, verb string) error {
	if !HandStarted(chat) {
		return nil
	}
	what := "OpenCode chat"
	if chat.Engine == pfmengine.OMP {
		what = pfmengine.MustLookup(chat.Engine).LongName + " chat"
	}
	return fmt.Errorf("%s %s runs in Herdr pane %s, a window pfm did not start: %s it there", what,
		cmp.Or(chat.Name, chat.ID), chat.Pane, verb)
}

// windowTarget is target with what proves a hand-started chat's pane, which no seat owns.
func windowTarget(chat headless.Chat, target CallTarget) CallTarget {
	if HandStarted(chat) {
		target.Engine, target.ID, target.Name = string(chat.Engine), chat.ID, chat.Name
	}
	return target
}
