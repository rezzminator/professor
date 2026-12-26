//go:build journey

package journey

import (
	"fmt"
	"strings"

	"github.com/rezzminator/professor/pfm/journey/harness"
)

// reloadTyped: the owner types typed (/pfm:reload and its flags) in the branch's chat; the chat comes back in a
// pane in place of its own with its session under a new engine process, still the only live chat. pfm's hook
// answers scheduled, gone from the screen as soon as the resting chat restarts: an answer that is seen must
// be that one. The step ends once the reload run has exited.
func reloadTyped(c *harness.Ctx, s State, typed, scheduled string) State {
	term := c.Terminal(s.Term)
	term.Type(typed + "\r")
	before := s.Chat.Engine
	c.Poll("a new engine for session "+s.Chat.Session, func() (bool, string) {
		if screen := unwrapped(term.Screen()); strings.Contains(screen, "Blocked by hook:") &&
			!strings.Contains(screen, scheduled) {
			return false, "pfm's hook answered other words than " + scheduled + ":\n" + screen
		}
		for pid, session := range engines(processes(c)) {
			if session == s.Chat.Session && pid != before {
				return true, ""
			}
		}
		return false, fmt.Sprintf("engines %v", engines(processes(c)))
	})
	reloadRunDone(c, s)
	term.WaitGone("/pfm:reload")
	term.WaitFor("❯")
	s.Chat.Engine = engineOf(c, s)
	s.Chat.Seat, s.Pane = reloadedSeat(c, s, s.Pane)
	fleetConsistent(c, s)
	return s
}

// reloadScheduled opens the row the fake Claude draws for pfm's block of a typed /pfm:reload with no settings, the
// restart line and the reload's own confirmation on the lines after it.
const reloadScheduled = "⎿ Blocked by hook: ↻ Reloading — same account, model and effort"

// reloadStashed: the owner types a draft and parks it with Ctrl-S, Claude's stash, leaving the composer empty,
// then types /pfm:reload (reloadTypedDrawn): the reload never presses Ctrl-S on the empty composer, which would
// bring the parked draft back ahead of its /exit, and no prompt of the chat ever carries the draft.
func reloadStashed(c *harness.Ctx, s State) State {
	term := c.Terminal(s.Term)
	draft := c.Unique("stash-me")
	term.Type(draft)
	term.WaitFor("❯ " + draft)
	term.Press(harness.Ctrl('s'))
	term.WaitGone(draft)
	s = reloadTypedDrawn(c, s)
	for _, text := range userTexts(c, transcriptOf(c, s)) {
		if strings.Contains(text, draft) {
			c.Failf(
				"the reloaded chat's transcript %s holds a prompt with the stashed draft: %q",
				transcriptOf(c, s),
				text,
			)
		}
	}
	return s
}
