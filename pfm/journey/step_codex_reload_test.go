//go:build journey

package journey

import (
	"fmt"
	"strings"

	"github.com/rezzminator/professor/pfm/journey/harness"
)

// codexReload: from a second terminal the owner aims `pfm chat reload` at the branch's Codex chat (its
// Herdr socket and pane); the chat comes back in a pane in place of its own with the same thread under a new
// Codex process (`codex resume {thread}`), still the only live chat on the socket.
func codexReload(c *harness.Ctx, s State) State {
	cli := c.Terminal(s.Term + "-cli")
	cli.WaitFor(prompt)
	before := s.Chat.Engine
	command := "pfm chat reload --sock " + herdrSocket(s) + " --pane " + s.Pane
	if code := shellRun(cli, "reload", command); code != 0 {
		c.Failf("%s exited %d, want 0", command, code)
	}
	c.Poll("a new Codex resuming thread "+s.Chat.Session, func() (bool, string) {
		table := processes(c)
		for pid, p := range table {
			if p.Engine == "codex" && p.Session == s.Chat.Session && pid != before &&
				strings.Contains(p.Args, " resume "+s.Chat.Session) {
				return true, ""
			}
		}
		return false, fmt.Sprintf("engines %v", engines(table))
	})
	reloadRunDone(c, s)
	c.Terminal(s.Term).WaitFor("Ask Codex to do anything")
	s.Chat.Engine = engineOf(c, s)
	s.Chat.Seat, s.Pane = reloadedSeat(c, s, s.Pane)
	tabLabel(c, s) // fails unless the chat's tab is still the session's only one
	fleetConsistent(c, s)
	return s
}

// reloadRunDone waits for the reload run of the branch's chat to exit, its new engine confirmed.
func reloadRunDone(c *harness.Ctx, s State) {
	c.Poll("the reload run of "+s.Chat.Session+" done", func() (bool, string) {
		run := reloadRun(c, s)
		return run == "", run
	})
}

// reloadedSeat waits for the reloaded chat's one live seat to stand on an open pane other than old, which is
// gone: Herdr replaces no pane's process, so a reload opens a pane beside the chat's and closes that one. No
// second seat of the chat may stay behind, in any state. It returns the seat's id and pane.
func reloadedSeat(c *harness.Ctx, s State, old string) (seat, pane string) {
	c.Poll("the live seat of "+s.Chat.Session+" on the pane that took the place of "+old, func() (bool, string) {
		held, panes := liveSeats(c, herdrSocket(s))[s.Chat.Session], herdrPanes(c, s)
		seat, pane = held[0], held[1]
		_, open := panes[pane]
		_, left := panes[old]
		rows := strings.TrimSpace(stateSQL(c, "select count(*) from seat where session_id = '"+s.Chat.Session+"'"))
		return open && !left && pane != old && rows == "1", fmt.Sprintf("seat %v of %s, panes %v", held, rows, panes)
	})
	return seat, pane
}
