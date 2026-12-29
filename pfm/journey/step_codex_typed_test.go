//go:build journey

package journey

import (
	"strings"

	"github.com/rezzminator/professor/pfm/journey/harness"
)

// codexTyped: the owner leaves the picker for the pane's shell, `cd`s into the demo project and types `cx
// --search`; the fake Codex draws in the same pane with the flag on its command line, pfm lists one live Codex
// chat on the branch's socket with its seat live on that pane, and Herdr holds that one pane in one tab, the
// workspace named for the project.
func codexTyped(c *harness.Ctx, s State) State {
	term := c.Terminal(s.Term)
	term.Press(harness.Esc)
	term.WaitFor(prompt)
	s.Project = s.Home + "/work/demo"
	term.Type("cd " + s.Project + " && cx --search\r")
	term.WaitFor("Ask Codex to do anything")
	s.Chat = oneLiveChat(c, s, "live-codex")
	s.Chat.Engine = engineOf(c, s)
	if args := processes(c)[s.Chat.Engine].Args; !strings.Contains(args+" ", " --search ") {
		c.Failf("the typed Codex chat runs %q, want the typed --search on it", args)
	}
	if panes := herdrPanes(c, s); len(panes) != 1 {
		c.Failf("Herdr lists panes %v after the typed cx, want only %s", panes, s.Pane)
	}
	tabLabel(c, s) // fails on a second tab
	if got := workspaceLabel(c, s); got != "demo" {
		c.Failf("Herdr workspace label of the typed chat = %q, want %q (the project, not home)", got, "demo")
	}
	fleetConsistent(c, s)
	return s
}
