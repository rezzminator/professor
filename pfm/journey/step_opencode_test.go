//go:build journey

package journey

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/journey/harness"
)

// opencodeNew: in the first pane of the branch's Herdr session the owner leaves the picker for the shell
// and types `pfm chat new --engine ox --name {name}`; the fake OpenCode draws in a new tab, and from its
// first paint that tab carries the chat's title, the owner's name (escape chat-birth/new-from-cli,
// OpenCode tab), then the idle mark ahead of it once the chat is at rest.
func opencodeNew(c *harness.Ctx, s State) State {
	c.Terminal(s.Term).Press(harness.Esc)
	s = chatNewInPane(c, s, "ox", "live-opencode")
	c.Poll("OpenCode chat "+s.Chat.Session+" at rest, its tab "+markedLabel("idle", s.Name),
		func() (bool, string) {
			label := paneTabLabel(c, s)
			if !namedLabel(label, s.Name) {
				c.Failf("OpenCode chat %s: its Herdr tab label %q, want %q under any state's mark", s.Chat.Session,
					label, s.Name)
			}
			return label == markedLabel("idle", s.Name), "tab " + label
		})
	fleetConsistent(c, s)
	return s
}

// opencodeRename: OpenCode's start report binds the chat's seat to OpenCode's own session (ses_…); the
// owner then retitles the session inside OpenCode (`/rename {name}`, before any turn), and pfm's Herdr
// plugin's title report names the chat's pfm row, its Herdr tab and its seat at once.
func opencodeRename(c *harness.Ctx, s State) State {
	c.Poll("OpenCode chat's seat "+s.Chat.Seat+" bound to an OpenCode session", func() (bool, string) {
		seats := liveSeats(c, herdrSocket(s))
		for session, seat := range seats {
			if len(seats) == 1 && strings.HasPrefix(session, "ses_") && seat == [2]string{s.Chat.Seat, s.Pane} {
				s.Chat.Session = session
				return true, ""
			}
		}
		return false, fmt.Sprintf("live seats %v", seats)
	})
	s.Name = c.Unique("retitled")
	c.Terminal(s.Term).Type("/rename " + s.Name + "\r")
	c.Poll("OpenCode chat "+s.Chat.Session+": row, tab and seat named "+s.Name, func() (bool, string) {
		seat := strings.TrimSpace(stateSQL(c,
			"select coalesce(name, '') from seat where state = 'live' and session_id = '"+s.Chat.Session+"'"))
		got := [3]string{lsName(c, s), paneTabLabel(c, s), seat}
		return got == [3]string{s.Name, markedLabel("idle", s.Name), s.Name}, fmt.Sprintf("row, tab, seat = %q", got)
	})
	fleetConsistent(c, s)
	return s
}

// opencodeCall: from a plain terminal the owner calls the OpenCode chat by its name; pfm says the chat
// has it, the answer paints there, and OpenCode's own store holds exactly
// that one prompt and its answer. Then he leaves a draft in the chat's message box and calls again:
// the chat answers that call too and the draft stays; he deletes it.
func opencodeCall(c *harness.Ctx, s State) State {
	term, owner := c.Terminal(s.Term), c.Terminal(s.Term+"-owner")
	owner.WaitFor(prompt)
	pong := c.Unique("pong")
	message := directive(turnStep(pong))
	out, errs, code := typedRun(c, owner, "call",
		"pfm chat call --allow-unsigned "+s.Name+" "+shellQuote(message))
	receipt := callReceipt(s.Name)
	if code != 0 || !receipt.MatchString(strings.TrimSuffix(out, "\n")) || errs != unsignedFromOwner {
		c.Failf("pfm chat call %s: exit %d, stdout %q, stderr %q; want exit 0, stdout matching %s, stderr %q",
			s.Name, code, out, errs, receipt, unsignedFromOwner)
	}
	term.WaitFor("⏺ " + pong)
	held := opencodeTexts(c, s)
	if want := []entry{{"user", message + unsignedFooter}, {"assistant", pong}}; !slices.Equal(held, want) {
		c.Failf("%s's stored messages after one call = %+v, want %+v", s.Name, held, want)
	}

	draft, over := c.Unique("draft"), c.Unique("over")
	term.Type(draft)
	term.WaitFor("┃  " + draft)
	out, errs, code = typedRun(c, owner, "draft-call",
		"pfm chat call --allow-unsigned "+s.Name+" "+shellQuote(directive(turnStep(over))))
	if code != 0 || !receipt.MatchString(strings.TrimSuffix(out, "\n")) || errs != unsignedFromOwner {
		c.Failf(
			"pfm chat call %s over a draft: exit %d, stdout %q, stderr %q; want exit 0, stdout matching %s, stderr %q",
			s.Name,
			code,
			out,
			errs,
			receipt,
			unsignedFromOwner,
		)
	}
	held = append(held, entry{"user", directive(turnStep(over)) + unsignedFooter}, entry{"assistant", over})
	c.Poll(s.Name+"'s store holding the call over the draft", func() (bool, string) {
		got := opencodeTexts(c, s)
		return slices.Equal(got, held), fmt.Sprintf("%+v\nwant %+v", got, held)
	})
	term.WaitScreen("the OpenCode message box keeping the draft "+draft+" after the call", func(screen string) bool {
		return strings.Contains(screen, "┃  "+draft)
	})
	for range draft {
		term.Press(harness.Backspace)
	}
	term.WaitScreen("the OpenCode message box empty", func(screen string) bool {
		return !strings.Contains(screen, draft)
	})
	fleetConsistent(c, s)
	return s
}

// opencodeTexts is every text OpenCode's store holds for the branch's chat, in order.
func opencodeTexts(c *harness.Ctx, s State) []entry {
	out := read(c, "sqlite3", "-cmd", ".timeout 5000", s.Home+"/.local/share/opencode/opencode.db",
		"select json_group_array(json_object('role', role, 'text', text)) from ("+
			"select json_extract(m.data, '$.role') role, json_extract(p.data, '$.text') text "+
			"from part p join message m on m.id = p.message_id where p.session_id = '"+s.Chat.Session+
			"' order by p.time_created)")
	var texts []entry
	if err := json.Unmarshal([]byte(out), &texts); err != nil {
		c.Failf("OpenCode's stored texts of %s: %v:\n%s", s.Chat.Session, err, out)
	}
	return texts
}

// opencodeEnd: the owner quits OpenCode; its chat, seat and engine are gone from the branch's socket.
func opencodeEnd(c *harness.Ctx, s State) State {
	term := c.Terminal(s.Term)
	term.Type("/exit\r")
	c.Poll("OpenCode chat "+s.Chat.Session+" gone from the chats, the seats and the engines",
		func() (bool, string) {
			ls := c.Read("pfm", "ls", "--tsv")
			seats := liveSeats(c, herdrSocket(s))
			_, engine := processes(c)[s.Chat.Engine]
			if ls.Code != 0 {
				// Between OpenCode's pane closing and its seat leaving live, pfm ls exits 1 for the whole
				// listing (builder B's fleet-reader defect, gather/herdrprobe.go): a state the poll waits out.
				return false, ls.Stderr
			}
			rows, _ := liveChats(c, herdrSocket(s))
			return len(rows) == 0 && len(seats) == 0 && !engine,
				fmt.Sprintf("chats %v, seats %v, engine %d alive %v", rows, seats, s.Chat.Engine, engine)
		})
	fleetConsistent(c, s)
	return s
}

// paneTabLabel is the label of the Herdr tab holding the branch's pane.
func paneTabLabel(c *harness.Ctx, s State) string {
	var panes struct {
		Result struct {
			Panes []struct {
				PaneID string `json:"pane_id"`
				TabID  string `json:"tab_id"`
			} `json:"panes"`
		} `json:"result"`
	}
	var tabs struct {
		Result struct {
			Tabs []struct {
				TabID string `json:"tab_id"`
				Label string `json:"label"`
			} `json:"tabs"`
		} `json:"result"`
	}
	paneOut, tabOut := read(c, herdrCLI(s, "pane", "list")...), read(c, herdrCLI(s, "tab", "list")...)
	if err := json.Unmarshal([]byte(paneOut), &panes); err != nil {
		c.Failf("herdr pane list: %v:\n%s", err, paneOut)
	}
	if err := json.Unmarshal([]byte(tabOut), &tabs); err != nil {
		c.Failf("herdr tab list: %v:\n%s", err, tabOut)
	}
	for _, pane := range panes.Result.Panes {
		for _, tab := range tabs.Result.Tabs {
			if pane.PaneID == s.Pane && tab.TabID == pane.TabID {
				return tab.Label
			}
		}
	}
	return fmt.Sprintf("(no tab of pane %s in %s %s)", s.Pane, paneOut, tabOut)
}
