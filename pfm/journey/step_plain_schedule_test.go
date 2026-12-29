//go:build journey

package journey

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/journey/harness"
)

// scheduleHidden: the branch's chat has ended. The owner kills it, so it is hidden, then arms a one-time
// schedule on it, and the scheduler's tick (`pfm internal schedule-fire`, the command pfm's timer runs)
// fires it once it is due: the chat runs that one turn with no terminal, its kill is lifted, its transcript
// holds the scheduled prompt once, answered, and it is closed again.
func scheduleHidden(c *harness.Ctx, s State) State {
	if r := c.Read("pfm", "chat", "kill", s.Chat.Session); r.Code != 0 {
		c.Failf("pfm chat kill %s exited %d: %s%s", s.Chat.Session, r.Code, r.Stderr, r.Stdout)
	}
	if got := hiddenRows(c, s.Chat.Session); got != "1" {
		c.Failf("killed rows for %s after pfm chat kill = %s, want 1", s.Chat.Session, got)
	}
	// The fire must read unseen in scheduleDismissed. crosschat's times have whole seconds, and pfm reads a fire in
	// the same second as the chat's last opening as seen: the step moves that opening to the epoch first.
	changed := strings.TrimSpace(stateSQL(c, "update meta set val = '1' where key = '"+
		chat.OpenedKey+s.Chat.Session+"'; select changes()"))
	if changed != "1" {
		c.Failf("stored openings of %s moved to the past = %s, want 1", s.Chat.Session, changed)
	}
	s.Schedule = scheduleDelivered(c, s)
	if got := hiddenRows(c, s.Chat.Session); got != "0" {
		c.Failf("killed rows for %s after the schedule woke it = %s, want 0", s.Chat.Session, got)
	}
	chatEnded(c, s.Chat.Session)
	return s
}

// scheduleDelivered arms a one-time schedule on the branch's chat, makes it due and runs the scheduler's
// tick until the schedule has fired; then the chat's transcript holds the scheduled message exactly once,
// pfm's history of it answers that message with the scheduled turn's reply, and no seat of it is live. It
// returns the schedule's id.
func scheduleDelivered(c *harness.Ctx, s State) string {
	reply := c.Unique("scheduled-reply")
	prompt := `a scheduled turn mock-engine: {"type":"turn","reply":"` + reply + `"}`
	set := c.Read("pfm", "chat", "schedule", "set", "--in", "1m", "--prompt", prompt, s.Chat.Session)
	id := strings.TrimSpace(set.Stdout)
	if set.Code != 0 || id == "" || strings.ContainsAny(id, " \n") {
		c.Failf("pfm chat schedule set on %s: exit %d, stdout %q, stderr %q; want exit 0 printing its id",
			s.Chat.Session, set.Code, set.Stdout, set.Stderr)
	}
	// The shortest delay is a minute: the step makes the schedule due now rather than wait it out.
	crosschatSQL(c, s, "update schedule set next_at = 1 where schedule_id = "+id)
	var tick string
	c.Poll("schedule "+id+" fired by pfm internal schedule-fire", func() (bool, string) {
		fire := c.Read("pfm", "internal", "schedule-fire")
		tick = fmt.Sprintf("exit %d: %s%s", fire.Code, fire.Stdout, fire.Stderr)
		// A one-time schedule that fired keeps its fire time, negated.
		fired := crosschatSQL(c, s, "select next_at < 0 from schedule where schedule_id = "+id)
		return fired == "1", "fired " + fired + "; the tick " + tick
	})
	c.Poll("chat "+s.Chat.Session+": the scheduled turn answered, no seat of it live", func() (bool, string) {
		seats := seatsWhere(c, "state = 'live' and session_id = '"+s.Chat.Session+"'")
		var delivered []string
		for _, text := range userTexts(c, transcriptOf(c, s)) {
			if strings.HasPrefix(text, prompt) {
				delivered = append(delivered, text)
			}
		}
		history := c.Read("sh", "-c", `cd "$1" && pfm chat history "$2"`, "sh", s.Project, s.Chat.Session)
		turns := historyTurn.FindAllStringSubmatch(history.Stdout, -1)
		answer := "(no scheduled turn)"
		for i, turn := range turns {
			if turn[1] == "user" && turn[2] == prompt && i+1 < len(turns) {
				answer = turns[i+1][1] + ": " + turns[i+1][2]
			}
		}
		return len(seats) == 0 && len(delivered) == 1 && answer == "assistant: "+reply,
			fmt.Sprintf("live seats %v, scheduled messages %q, history's turn after it %q (history exit %d: %s);"+
				" the firing tick %s", seats, delivered, answer, history.Code, history.Stderr, tick)
	})
	return id
}

// scheduleDismissed: the woken chat's schedule fired and nobody has looked, so the picker pins its row on
// top. The owner opens the picker in a terminal of his own, steps to the row (its dossier names its session),
// arms the carousel's last action (one Left from open) and presses Enter: the picker stays drawn saying the
// row is dismissed, the chat is not opened in it, and `pfm chat schedule ls` lists its fired one-time schedule
// no more, as after an open.
func scheduleDismissed(c *harness.Ctx, s State) State {
	session := s.Chat.Session
	if got := unseenSchedule(c, s.Schedule); got != "yes" {
		c.Failf("schedule %s of %s before the dismiss reads UNSEEN %q, want yes", s.Schedule, session, got)
	}
	term := c.Terminal("schedule-dismiss")
	term.WaitFor(prompt)
	term.Type("pfm\r")
	// The footer's last key, the screen's last line: the picker's first frame goes out before its terminal
	// has said it keeps synchronized updates, so it may show half drawn, and it draws from the top, its
	// selected row long before the dossier the walk reads; once the last line shows, the frame is whole.
	term.WaitFor("⌃O  reboot")
	// The flag comes with crosschat's answer, after the first frame; a dismiss before it is refused.
	term.WaitScreen("the fired chat's row pinned above every other", firedPinned.MatchString)
	// The dossier beside the selected row ends its session id; a row's name is the chat's prompt, shared by
	// the day's other chats.
	tail := session[len(session)-12:]
	// The pin lands above the row the picker opened on, and the cursor stays on that row: he steps up.
	pickerWalk(term, harness.Up, "fired chat "+session, func(string) bool {
		return strings.Contains(term.Screen(), tail)
	})
	term.Press(harness.Left)
	term.WaitScreen("the dismiss action armed", func(screen string) bool { return enterDismisses.MatchString(screen) })
	term.Press(harness.Enter)
	term.WaitScreen("the picker drawn, saying the row is dismissed", func(screen string) bool {
		return strings.Contains(screen, "dismissed — ") && strings.Contains(screen, tail) &&
			!strings.Contains(screen, prompt)
	})
	if got := unseenSchedule(c, s.Schedule); got != "" {
		c.Failf("schedule %s of %s after the dismiss is listed with UNSEEN %q, want it gone: "+
			"a fired one-time schedule is done once seen", s.Schedule, session, got)
	}
	term.Press(harness.Esc)
	promptBack(term, "the prompt back under the closed picker")
	return s
}

// firedPinned matches the deck opening on a closed chat's row: unpinned, new chats and notices come first.
var firedPinned = regexp.MustCompile(`╭─ fleet[^\n]*\n[^\n]*╭─[^\n]*\n[^\n]*↻ a turn `)

// enterDismisses matches the picker's footer key cap naming dismiss as what Enter does.
var enterDismisses = regexp.MustCompile(`⏎\s+dismiss\s`)

// hiddenRows counts the killed rows of session.
func hiddenRows(c *harness.Ctx, session string) string {
	return strings.TrimSpace(stateSQL(c, "select count(*) from hidden where uuid = '"+session+"'"))
}

// liveEngine is the pid of session's one engine, 0 when none or several run.
func liveEngine(c *harness.Ctx, session string) int {
	var found []int
	for pid, id := range engines(processes(c)) {
		if id == session {
			found = append(found, pid)
		}
	}
	if len(found) != 1 {
		return 0
	}
	return found[0]
}

// unseenSchedule is the UNSEEN column of schedule id in `pfm chat schedule ls`, "" when it lists none.
func unseenSchedule(c *harness.Ctx, id string) string {
	for _, line := range strings.Split(read(c, "pfm", "chat", "schedule", "ls"), "\n") {
		if row := strings.Fields(line); len(row) > 0 && row[0] == id {
			cells := scheduleCells.Split(line, -1)
			if len(cells) < 6 {
				c.Failf("pfm chat schedule ls row %q has %d columns, want 7", line, len(cells))
			}
			return cells[5]
		}
	}
	return ""
}

// scheduleCells parts the columns of `pfm chat schedule ls`.
var scheduleCells = regexp.MustCompile(`\s{2,}`)

// crosschatSQL runs one statement on crosschat's own store, where schedules live.
func crosschatSQL(c *harness.Ctx, s State, statement string) string {
	return strings.TrimSpace(read(c, "sqlite3", "-cmd", ".timeout 5000",
		filepath.Join(s.Home, ".local", "state", "crosschat", "crosschat.db"), statement))
}
