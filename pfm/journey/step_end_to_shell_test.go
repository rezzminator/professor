//go:build journey

package journey

import (
	"fmt"
	"strings"

	"github.com/rezzminator/professor/pfm/journey/harness"
)

// endToShell: the owner types a plain /exit in the branch's chat (Codex has no /exit d, so this is its
// every clean end); the pane stays, its shell prompt back in the chat's place, and no live chat, seat, or
// engine process of that chat is left.
func endToShell(c *harness.Ctx, s State) State {
	term := c.Terminal(s.Term)
	term.Type("/exit\r")
	term.WaitScreen("the shell's prompt as the pane's last line", func(screen string) bool {
		last := ""
		for _, line := range strings.Split(screen, "\n") {
			if text := strings.TrimSpace(paneText(line)); strings.Contains(line, "│") && text != "" {
				last = text
			}
		}
		return strings.HasPrefix(last, prompt)
	})
	c.Poll("chat "+s.Chat.Session+" gone from the chats, the seats and the engines, pane "+s.Pane+" kept",
		func() (bool, string) {
			rows, _ := liveChats(c, herdrSocket(s))
			seats := liveSeats(c, herdrSocket(s))
			engine := ""
			if p, ok := processes(c)[s.Chat.Engine]; ok {
				engine = p.Args
			}
			_, kept := herdrPanes(c, s)[s.Pane]
			seen := fmt.Sprintf("chats %v, seats %v, engine %q, pane %s kept %v", rows, seats, engine, s.Pane, kept)
			return len(rows) == 0 && len(seats) == 0 && engine == "" && kept, seen
		})
	fleetConsistent(c, s)
	return s
}
