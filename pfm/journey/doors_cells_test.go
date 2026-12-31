//go:build journey

package journey

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/journey/harness"
)

// The cells of the chat-function matrix each herdr-mesh step plays from inside its live Claude chat,
// in the state the step holds: a chat alone (aloneDoors), the child working and then idle
// (busyDoors, idleDoors), the child ended and reopened (deadChildDoors, reopenedDoors), a chat ended
// before its first prompt (deadChatDoors), and the chats a chat starts, a Codex one among them
// (startedDoors). Each function is played through pfm's own command; crosschat's tools, whose
// answers its own suite holds, are called where the chat starts, calls, kills or ends one.

// aloneDoors: the chat, alone in its Herdr session and mid-turn, asks who it is, lists, inspects,
// captures, resolves, saves and renames itself, reads its own transcript and history, and calls every
// function on a name no chat holds.
func aloneDoors(c *harness.Ctx, term *harness.Terminal, s *State) {
	sock, id, name := herdrSocket(*s), s.Chat.Session, s.Name
	n := c.Unique("nosuch")
	transcript := projectTranscript(s, id)
	saved := s.Home + "/" + c.Unique("saved") + ".md"
	c.Cleanup(func() {
		if r := c.Read("rm", "-f", saved); r.Code != 0 {
			c.Logf("teardown: rm %s exited %d: %s", saved, r.Code, r.Stderr)
		}
	})
	// pfm logs a kill, unkill or end of no chat as a failed state transition: these are the refusals the
	// cells ask for.
	for _, refused := range []string{
		`"err":"chat kill exited 4"`, `"err":"chat unkill exited 4"`, `"err":"chat end exited 4"`,
		`"err":"chat name exited 4"`,
	} {
		c.Expect(refused)
	}
	// The chat's own state mid-turn is Herdr's answer, which the fake engine's turn leaves to timing:
	// working read from the transcript while Herdr knows none, or idle once Herdr says so.
	busy := statusJSON{
		"name": name, "state": "working", "idle_seconds": idleSeconds, "engine": "cc",
		"model": "claude-sonnet-4-5", "cwd": s.Project, "session_id": id, "socket": sock,
	}
	quiet := withLast(busy, "")
	quiet["state"] = "idle"
	selfStatus := func(step map[string]any, last string) door {
		return door{step: step, check: oneOf(statusIs(0, withLast(busy, last)), statusIs(0, withLast(quiet, last)))}
	}
	gone := "{\n  \"name\": \"" + n + "\",\n  \"state\": \"not-found\",\n  \"idle_seconds\": 0,\n  \"engine\": \"\"\n}\n" +
		"pfm chat: no chat named \"" + n + "\"\n"
	answers := playDoors(
		c,
		term,
		s,
		"the chat alone",
		cliIs("pfm whoami", 0, name+"\n"),
		cliIs("pfm chat whoami", 0, name+"\n"),
		selfStatus(cli("pfm chat status self --json"), `T Bash|{"command":"pfm chat status self --json"}`),
		door{
			step: cli("pfm chat ls"),
			check: cliRows("live chats in this repo (machine · name · session · state · herdr · last "+
				"activity):", []string{name}, name+" "+name+" * native"),
		},
		cliIs("pfm chat last self", 3, fmt.Sprintf("pfm chat last: %q has not answered yet\n", name)),
		cliIs("pfm chat capture self | tail -n 4 | head -n 3", 0, rule+"\n❯\n"+rule+"\n"),
		cliIs("pfm chat resolve "+name, 0, sock+"\t"+name+"\t"+id+"\n"),
		cliMatch("pfm chat save "+saved, 0, `Appended transcript \(1 user records\) \+ env snapshot -> `+
			regexp.QuoteMeta(saved)+` \(\d+ bytes total\)\n`),
		cliIs("pfm chat name self "+name+"-x", 0, "named "+id+" -> "+name+"-x\n"),
		cliIs("pfm chat name self "+name, 0, "named "+id+" -> "+name+"\n"),
		door{step: cli("pfm chat read self --json --tail 1"), check: readTail(
			name,
			"cc",
			transcript,
			true,
			map[string]any{
				"role":  "tool",
				"tool":  "Bash",
				"input": `{"command":"pfm chat read self --json --tail 1"}`,
			},
		)},
		cliIs("pfm chat history "+id[:8]+" | head -n 1", 0, "== "+transcript+" · last 20 messages ==\n"),
		// The chat addresses itself as self: resolve and open answer as for its name.
		cliIs("pfm chat resolve self", 0, sock+"\t"+name+"\t"+id+"\n"),
		cliIs("pfm chat open self", 0, ""),
		cliIs("pfm chat find /dev/null", 2, "pfm chat find: excerpt has no line of 20+ characters to search for\n"),
		cliIs("pfm chat status "+n+" --json", 4, gone),
		cliIs("pfm chat read "+n+" --json", 4, gone),
		cliIs("pfm chat last "+n, 4, notFound(n)),
		cliIs("pfm chat capture "+n, 4, notFound(n)),
		cliIs("pfm chat keys "+n+" Escape", 4, notFound(n)),
		cliIs("pfm chat call "+n+" hi", 4, fmt.Sprintf("pfm chat: no chat named %q\n", n)),
		cliIs("pfm chat resolve "+n, 4, notFound(n)),
		cliIs("pfm chat kill "+n, 4, notFound(n)),
		cliIs("pfm chat unkill "+n, 4, notFound(n)),
		cliIs("pfm chat open "+n, 4, notFound(n)),
		cliIs("pfm chat name "+n+" zz", 4, notFound(n)),
		cliIs("pfm chat end "+n, 4, notFound(n)),
		cliIs("pfm chat watch "+n+" --once", 4, notFound(n)),
		cliIs("pfm chat ask "+n+" hi", 4, notFound(n)),
		cliIs("pfm chat stream "+n, 4, notFound(n)),
		cliIs("pfm chat modal "+n+" deny 1", 4, notFound(n)),
		cliIs("pfm chat recover "+n, 1,
			fmt.Sprintf("pfm chat recover: no rollout found for thread %q under %s/.codex/sessions\n", n, s.Home)),
	)
	// The save names the size it wrote; the file holds exactly that.
	const save = 7
	size := regexp.MustCompile(`\((\d+) bytes total\)`).FindStringSubmatch(answers[save].Text)
	if got := strings.TrimSpace(read(c, "sh", "-c", `wc -c <"$1"`, "sh", saved)); len(size) != 2 || got != size[1] {
		c.Failf("%s holds %s bytes, its save answered %q", saved, got, answers[save].Text)
	}
}

// busyDoors: the chat inspects its child while the child's first turn holds, then calls it: the message reaches the working agent, where it queues behind the turn
// (escape chat-mesh/call-busy-queues).
func busyDoors(c *harness.Ctx, term *harness.Terminal, s *State, hold, queued string) {
	child, id, sock := s.Mesh.ChildName, s.Mesh.Child.Session, herdrSocket(*s)
	prompt := `mock-engine: {"type":"hold","until_gone":"` + hold + `"}`
	status := statusJSON{
		"name": child, "state": "working", "idle_seconds": idleSeconds, "engine": "cc", "cwd": s.Project,
		"session_id": id, "socket": sock, "last": "U " + prompt,
	}
	playDoors(c, term, s, "the child working",
		cliStatus(child, 0, status),
		cliIs("pfm chat last "+child, 3, fmt.Sprintf("pfm chat last: %q has not answered yet\n", child)),
		cliIs("pfm chat resolve "+child, 0, sock+"\t"+child+"\t"+id+"\n"),
		door{step: cli("pfm chat read " + child + " --json --tail 2"), check: readTail(child, "cc",
			projectTranscript(s, id), false, map[string]any{"role": "user", "text": prompt})},
		door{
			step:  cli("pfm chat call " + child + " " + shellQuote(directive(turnStep(queued)))),
			check: delivered(child),
		},
		// The ledger names both ends of that call; comms has no MCP twin.
		cliIs(`pfm chat comms --json | grep -o '"name":"`+s.Name+`","session":"[^"]*"},"to":{"target":"`+child+
			`"' | tail -n 1 | cut -d , -f 1,3`, 0, `"name":"`+s.Name+`","to":{"target":"`+child+"\"\n"),
	)
}

// idleDoors: once the child's first turn is released and the call queued behind it answered, the chat
// inspects it again, captures it, sends it a key, watches and streams it, asks it and calls it, then
// reads the answer. It leaves the child's turn over in Herdr's eyes,
// as the call step meets it.
func idleDoors(c *harness.Ctx, term *harness.Terminal, s *State, hold, queued string) {
	child, id, sock, pane := s.Mesh.ChildName, s.Mesh.Child.Session, herdrSocket(*s), s.Mesh.ChildPane
	prompt := `mock-engine: {"type":"hold","until_gone":"` + hold + `"}`
	queuedAsk, signature := directive(turnStep(queued)), crosschatSignature(s.Name, s.Project)
	status := statusJSON{
		"name": child, "state": "idle", "idle_seconds": idleSeconds, "engine": "cc", "model": "claude-sonnet-4-5",
		"cwd": s.Project, "session_id": id, "socket": sock, "last": "A " + queued,
	}
	asked, called := c.Unique("asked"), c.Unique("called")
	watched := `IDLE ` + regexp.QuoteMeta(child) + ` idle_seconds=\d+\n`
	playDoors(
		c,
		term,
		s,
		"the child idle",
		cliMatch("pfm chat watch "+child+" --once", 0, watched),
		cliStatus(child, 0, status),
		cliIs("pfm chat last "+child, 0, queued+"\n"),
		cliIs("pfm chat capture "+child+" | tail -n 4 | head -n 3", 0, rule+"\n❯\n"+rule+"\n"),
		cliIs("pfm chat resolve "+child, 0, sock+"\t"+child+"\t"+id+"\n"),
		door{step: cli("pfm chat read " + child + " --json --tail 2"), check: readTail(child, "cc",
			projectTranscript(s, id), true, map[string]any{"role": "user", "text": queuedAsk + signature},
			map[string]any{"role": "assistant", "text": queued})},
		cliIs("pfm chat keys "+child+" Escape", 0, child+"\t1 key(s)\tEscape\n"),
		cliIs(
			"pfm chat stream "+child+" --from-start --no-follow",
			0,
			"U "+prompt+"\nA ok\nU "+queuedAsk+condensed(signature)+
				"\nA "+queued+"\n",
		),
		cliIs("pfm chat ask --settle 1 "+child+" "+shellQuote(directive(turnStep(asked))), 0, asked+"\n"),
		door{
			step:  cli("pfm chat call " + child + " " + shellQuote(directive(turnStep(called)))),
			check: delivered(child),
		},
		// `call` answers once crosschat holds the message, the turn not yet begun: an idle watched now is the old one.
		cliIs("until pfm chat last "+child+" 2>&1 | grep -qx "+called+"; do :; done", 0, ""),
		cliMatch("pfm chat watch "+child+" --once", 0, watched),
		cliIs("pfm chat last "+child, 0, called+"\n"),
	)
	// Herdr marks a turn over once its hook lands; a pane out of view whose turn ended reads done.
	c.Poll("Herdr status idle or done for "+pane, func() (bool, string) {
		got := herdrStatus(c, *s, pane)
		return got == "idle" || got == "done", "status " + got
	})
}

// deadChildDoors: the chat inspects and captures the child the branch ended, dormant with turns,
// lists it and reopens it, switching back to its own tab, where the next cells are typed.
func deadChildDoors(c *harness.Ctx, term *harness.Terminal, s *State) {
	child, id := s.Mesh.ChildName, s.Mesh.Child.Session
	var answered string
	for _, entry := range entries(c, child) {
		if entry.Role == "assistant" {
			answered = entry.Text
		}
	}
	childStatus := statusJSON{
		"name": child, "state": "dead", "idle_seconds": idleSeconds, "engine": "cc", "model": "claude-sonnet-4-5",
		"cwd": s.Project, "session_id": id, "last": "A " + answered,
	}
	playDoors(
		c,
		term,
		s,
		"the ended child",
		cliStatus(child, 3, childStatus),
		cliIs("pfm chat last "+child, 0, answered+"\n"),
		cliIs("pfm chat capture "+child, 3, fmt.Sprintf("pfm chat capture: %q is not running\n", child)),
		door{
			step: cli("pfm chat ls --all"),
			check: cliRows("live chats everywhere (machine · name · session · state · herdr · "+
				"dir · last activity):", []string{s.Name, s.Mesh.PeerName, child},
				s.Name+" "+s.Name+" * native", s.Mesh.PeerName+" "+s.Mesh.PeerSock+" idle attached"),
		},
		cliIs("pfm chat open "+child+" && pfm chat switch "+s.Chat.Session+" > /dev/null", 0, ""),
	)
}

// reopenedDoors: once the child deadChildDoors reopened and ended is dead, the chat reopens it with
// pfm chat open and ends it again.
func reopenedDoors(c *harness.Ctx, term *harness.Terminal, s *State) {
	child := s.Mesh.ChildName
	c.Cleanup(func() {
		if r := c.Read("pfm", "chat", "status", child, "--json"); r.Code != 0 {
			return
		}
		if r := c.Read("pfm", "chat", "end", child); r.Code != 0 {
			c.Logf("teardown: pfm chat end %s exited %d: %s%s", child, r.Code, r.Stderr, r.Stdout)
		}
	})
	ended := `(end scheduled|ended) ` + s.Mesh.Child.Session + `\n`
	notLive(c, child)
	playDoors(c, term, s, "the child reopened again",
		cliIs("pfm chat open "+child, 0, ""),
		cliMatch("pfm chat end "+child, 0, ended),
	)
	notLive(c, child)
}

// deadChatDoors: the chat inspects and calls the chat the owner ended before its first prompt, kills,
// unkills and lists it.
func deadChatDoors(c *harness.Ctx, term *harness.Terminal, s *State, dead, deadID string) {
	deadStatus := statusJSON{
		"name": dead, "state": "dead", "idle_seconds": idleSeconds, "engine": "cc", "session_id": deadID,
		"cwd": s.Home + "/work/demo",
	}
	playDoors(
		c,
		term,
		s,
		"the chat ended unprompted",
		cliStatus(dead, 3, deadStatus),
		cliIs("pfm chat last "+dead, 3, fmt.Sprintf("pfm chat last: %q has not answered yet\n", dead)),
		cliIs("pfm chat call "+dead+" hi", 0, waitsForReopen(dead)+"\n"),
		cliIs("pfm chat kill "+dead, 0, "killed "+deadID+"\tde-listed only, no live pane closed\n"),
		cliIs("pfm chat unkill "+dead, 0, "unkilled "+deadID+"\n"),
		door{
			step: cli("pfm chat ls --all"),
			check: cliRows("live chats everywhere (machine · name · session · state · herdr · "+
				"dir · last activity):", []string{s.Name, dead}, s.Name+" "+s.Name+" * native"),
		},
	)
}

// startedDoors: the chat starts two Claude chats and a Codex chat with pfm chat new; then it plays
// every function on the Codex chat, kills one Claude chat through crosschat's kill tool, and has the
// other end itself through its exit tool. Each kill that says it closed a pane leaves neither
// that pane nor the chat's engine running (escape chat-mesh/kill-closes-pane).
func startedDoors(c *harness.Ctx, term *harness.Terminal, s *State) {
	sock := herdrSocket(*s)
	claude, codex, victim := c.Unique("started"), c.Unique("cx"), c.Unique("victim")
	c.Cleanup(func() {
		for _, name := range []string{claude, codex, victim} {
			if r := c.Read("pfm", "chat", "status", name, "--json"); r.Code != 0 {
				continue
			}
			if r := c.Read("pfm", "chat", "end", name); r.Code != 0 {
				c.Logf("teardown: pfm chat end %s exited %d: %s%s", name, r.Code, r.Stderr, r.Stdout)
			}
		}
	})
	born := `%s\t%s\therdr\t` + regexp.QuoteMeta(sock) + `\tw[0-9A-Za-z]+:p[0-9A-Za-z]+\tstarting\n`
	playDoors(c, term, s, "the chats it starts",
		cliMatch("pfm chat new --engine cc --name "+claude, 0, fmt.Sprintf(born, "cc", claude)),
		cliMatch("pfm chat new --engine cx --name "+codex, 0, fmt.Sprintf(born, "cx", codex)),
		cliMatch("pfm chat new --engine cc --name "+victim, 0, fmt.Sprintf(born, "cc", victim)),
	)
	// An idle answer can still carry the provisional id (pending:{chat id}) of a chat whose engine has
	// begun no session, and its seat can lack its pane: the cells below need the final ones of both.
	ids := map[string]string{}
	var seats map[string][2]string
	c.Poll(claude+", "+codex+" and "+victim+" idle, each with its session's id and pane", func() (bool, string) {
		seats = liveSeats(c, sock)
		var seen []string
		for _, name := range []string{claude, codex, victim} {
			r := c.Read("pfm", "chat", "status", name, "--json")
			var status struct {
				State   string `json:"state"`
				Session string `json:"session_id"`
			}
			if json.Unmarshal([]byte(r.Stdout), &status) != nil || status.State != "idle" ||
				strings.HasPrefix(status.Session, "pending:") || seats[status.Session][1] == "" {
				return false, fmt.Sprintf("%s%sseats %v", r.Stdout, r.Stderr, seats)
			}
			ids[name] = status.Session
			seen = append(seen, r.Stdout)
		}
		return true, strings.Join(seen, "")
	})
	statsRows(c, s.Name, claude, codex, victim)
	cxID, cxPane := ids[codex], seats[ids[codex]][1]
	victimID, victimPane := ids[victim], seats[ids[victim]][1]
	switchDoors(c, term, s, codex, cxPane, seats[s.Chat.Session][1])
	twin := victim + `#[0-9a-f-]+ \((?:codex|claude), idle\)`
	twins := `"` + victim + `" matches 2 chats: ` + twin + ", " + twin
	recovered := s.Home + "/.codex/recovered-" + cxID
	c.Cleanup(func() {
		if r := c.Read("rm", "-rf", recovered); r.Code != 0 {
			c.Logf("teardown: rm -rf %s exited %d: %s", recovered, r.Code, r.Stderr)
		}
	})
	cxStatus := statusJSON{
		"name": codex, "state": "idle", "idle_seconds": idleSeconds, "engine": "cx", "model": "codex-fixture-model",
		"cwd": s.Project, "session_id": cxID, "socket": sock,
	}
	excerptName, called := c.Unique("cxasked"), c.Unique("cxcalled")
	// Longer than the 64 characters a listing shows of a prompt: another branch's Claude chat that lists the
	// machine's chats just now would else hold the whole excerpt in its own transcript. A longer reason
	// here would run past what `pfm chat stream` shows of one message.
	asked := "too long to list: " + excerptName
	excerpt := "/tmp/" + excerptName
	c.Cleanup(func() {
		if r := c.Read("rm", "-f", excerpt); r.Code != 0 {
			c.Logf("teardown: rm -f %s exited %d: %s", excerpt, r.Code, r.Stderr)
		}
	})
	c.Expect(`"err":"chat end exited 3"`) // the end of the Codex chat its kill closed
	playDoors(
		c,
		term,
		s,
		"a Codex chat",
		cliStatus(codex, 0, cxStatus),
		cliIs("pfm chat last "+codex, 3, fmt.Sprintf("pfm chat last: %q has not answered yet\n", codex)),
		cliIs("pfm chat capture "+codex+" | tail -n 2", 0, "\ncodex-fixture-model · "+s.Project+"\n"),
		cliIs("pfm chat resolve "+codex, 0, sock+"\t"+codex+"\t"+cxID+"\n"),
		cliMatch("pfm chat read "+codex+" --json --tail 2", 0, `\{\n  "engine": "cx",\n  "entries": \[\],\n  "name": "`+
			codex+`",\n  "path": "`+regexp.QuoteMeta(s.Home)+`/\.codex/sessions/\d{4}/\d\d/\d\d/rollout-[\dT-]+-`+cxID+
			`\.jsonl",\n  "truncated": false\n\}\n`),
		cliIs("pfm chat keys "+codex+" Escape", 0, codex+"\t1 key(s)\tEscape\n"),
		cliIs("pfm chat ask --settle 1 "+codex+" "+shellQuote(directive(turnStep(asked))), 0, asked+"\n"),
		door{
			step:  cli("pfm chat call " + codex + " " + shellQuote(directive(turnStep(called)))),
			check: delivered(codex),
		},
		// Codex takes a delivered message from its queue: until that turn has begun and answered, `last` refuses.
		cliIs("until pfm chat last "+codex+" 2>&1 | grep -qx "+called+"; do :; done", 0, ""),
		cliMatch("pfm chat watch "+codex+" --once", 0, `IDLE `+codex+` idle_seconds=\d+\n`),
		cliIs("pfm chat last "+codex, 0, called+"\n"),
		cliIs(
			"pfm chat stream "+codex+" --from-start --no-follow",
			0,
			fmt.Sprintf(
				"U %[1]s%[6]s\nA %[4]s\nU %[2]s%[3]s\nA %[5]s\n",
				directive(
					turnStep(asked),
				),
				directive(turnStep(called)),
				condensed(crosschatSignature(s.Name, s.Project)),
				asked,
				called,
				condensed(askSignature(s.Name, s.Project)),
			),
		),
		cliMatch("pfm chat history "+cxID[:8]+" | head -n 1", 0, "== "+regexp.QuoteMeta(s.Home)+
			`/\.codex/sessions/\d{4}/\d\d/\d\d/rollout-[\dT-]+-`+cxID+`\.jsonl · last 20 messages ==\n`),
		// pfm chat find searches Claude transcripts only, so the Codex chat's own excerpt is refused.
		cliIs(
			"printf '%s\\n' "+shellQuote(directive(turnStep(asked)))+" > "+excerpt+" && pfm chat find "+excerpt,
			2,
			"pfm chat find: no session contains the excerpt in the Claude transcripts searched (Codex, OpenCode and omp "+
				"sessions are not searched); try a longer or more distinctive chunk\n",
		),
		cliIs("pfm chat modal "+codex+" deny 1", 0, "modal denied on "+codex+"\n"),
		// The schedule table is machine-wide (other branches arm their own), so the cell counts the rows of the id
		// it just created.
		cliMatch("id=$(pfm chat schedule set --every 1h --prompt ping "+codex+") && pfm chat schedule ls | "+
			`awk -v id="$id" '$1 == id { n++ } END { print n " listed" }' && pfm chat schedule rm "$id"`, 0,
			`1 listed\nremoved schedule \d+\n`),
		cliIs("pfm chat open "+codex, 0, ""),
		// Named as the victim, two chats answer one name: resolve refuses it.
		cliIs("pfm chat name "+codex+" "+victim, 0, "named "+cxID+" -> "+victim+"\n"),
		cliMatch("pfm chat resolve "+victim, 2, "pfm chat: "+twins+`\n`),
		cliIs("pfm chat name "+cxID+" "+codex, 0, "named "+cxID+" -> "+codex+"\n"),
		cliIs("pfm chat recover "+cxID, 0, fmt.Sprintf("messages=4 carried=0 malformed=0\nrecovered thread %[2]s\n"+
			"  %[1]s/brief.md\n  %[1]s/compaction-memory.md\n  %[1]s/transcript.md\n\nBrief a replacement seat with:\n"+
			"  pfm chat call <socket> 'RECOVERY: read %[1]s/brief.md, then compaction-memory.md, then the end of "+
			"transcript.md.'\n", recovered, cxID)),
		cliMatch("pfm chat kill "+codex, 0, `killed `+cxID+`\tclosing pane `+cxPane+` on socket \S+\n`),
		// A kill answers before its engine has closed: the cells after it judge a chat that is gone.
		cliIs("until pfm chat status "+codex+" --json | grep -q '\"dead\"'; do :; done", 0, ""),
		cliIs("pfm chat unkill "+codex, 0, "unkilled "+cxID+"\n"),
		cliIs("pfm chat end "+codex, 3, fmt.Sprintf("pfm chat end: %q is not running\n", codex)),
		mcpMatch("end_chat", map[string]any{"chat": victim}, killPending(victim)),
		door{
			step:  cli("pfm chat call " + claude + " " + shellQuote(directive(mcpStep("end_chat", map[string]any{})))),
			check: delivered(claude),
		},
	)
	notLive(c, claude)
	c.Poll("the panes and engines of the killed "+codex+" and "+victim+" gone", func() (bool, string) {
		panes, table := herdrPanes(c, *s), processes(c)
		var alive []string
		for _, pane := range []string{cxPane, victimPane} {
			if _, open := panes[pane]; open {
				alive = append(alive, "pane "+pane)
			}
		}
		for _, p := range table {
			if p.Session == cxID || p.Session == victimID {
				alive = append(alive, fmt.Sprintf("engine %d of session %s", p.Pid, p.Session))
			}
		}
		return len(alive) == 0, strings.Join(alive, ", ")
	})
	if problem := matches(0, killPending(claude))(mcpSaid(c, claude, ids[claude])); problem != "" {
		c.Failf("%s's exit through crosschat: %s", claude, problem)
	}
}

// switchDoors: the chat shows its person a named chat, then an unnamed one it starts, each time switching
// back to itself by its session id (the seat path that skips the fleet scan), as every later cell is typed
// into the focused pane; then it ends the unnamed chat.
func switchDoors(c *harness.Ctx, term *harness.Terminal, s *State, named, namedPane, ownPane string) {
	sock := herdrSocket(*s)
	at := func(name, pane string) string {
		return fmt.Sprintf("switched to %[1]s\t%[1]s lives in Herdr pane %[2]s (%[3]s)\n", name, pane, sock)
	}
	unnamed := regexp.QuoteMeta(filepath.Base(s.Project)) + "-[0-9a-f]{4}"
	back := " && pfm chat switch " + s.Chat.Session
	answers := playDoors(c, term, s, "the chats it switches to",
		cliIs("pfm chat switch "+named+back, 0, at(named, namedPane)+at(s.Name, ownPane)),
		cliMatch("pfm chat new --engine cc --cwd "+shellQuote(s.Project)+" --switch"+back, 0,
			`switched to `+unnamed+`\t`+unnamed+` lives in Herdr pane w[0-9A-Za-z]+:p[0-9A-Za-z]+ \(`+
				regexp.QuoteMeta(sock)+`\)\n`+regexp.QuoteMeta(at(s.Name, ownPane))),
	)
	pane := regexp.MustCompile(`Herdr pane (\S+) `).FindStringSubmatch(answers[1].Text)[1]
	var id string
	c.Poll("the live seat of the unnamed chat in pane "+pane, func() (bool, string) {
		seats := liveSeats(c, sock)
		for session, seat := range seats {
			if seat[1] == pane {
				id = session
				return true, session
			}
		}
		return false, fmt.Sprint(seats)
	})
	if r := c.Read("pfm", "chat", "end", id); r.Code != 0 {
		c.Failf("pfm chat end %s, the unnamed chat in pane %s, exited %d: %s%s", id, pane, r.Code, r.Stderr, r.Stdout)
	}
}

// projectTranscript is the path of s's project's Claude transcript of session id.
func projectTranscript(s *State, id string) string {
	return s.Home + "/.claude/projects/" + strings.ReplaceAll(s.Project, "/", "-") + "/" + id + ".jsonl"
}

// oneOf is a check that the answer passes one of checks; it names what each wanted.
func oneOf(checks ...func(answer) string) func(answer) string {
	return func(got answer) string {
		var problems []string
		for _, check := range checks {
			problem := check(got)
			if problem == "" {
				return ""
			}
			problems = append(problems, problem)
		}
		return strings.Join(problems, "; or ")
	}
}

// delivered is a check that `pfm chat call` reached the chat of that name.
func delivered(name string) func(answer) string {
	return func(got answer) string {
		pattern := callReceipt(name)
		body, found := strings.CutSuffix(got.Text, "\n")
		if got.Code != 0 || !found || !pattern.MatchString(body) {
			return fmt.Sprintf("want code 0, text matching %s then a newline", pattern)
		}
		return ""
	}
}

// mcpMatch is crosschat's tool called with input, answering with no tool error a text pattern matches
// whole.
func mcpMatch(tool string, input map[string]any, pattern string) door {
	return door{step: mcpStep(tool, input), check: matches(0, pattern)}
}

// killPending is the pattern of what crosschat's end_chat answers for the running chat named name.
func killPending(name string) string {
	return `kill pending: "` + regexp.QuoteMeta(name) + `" \([0-9a-f-]+\) stops when its turn ends; unkill cancels it`
}

// cliRows is a check that `pfm chat ls` answered header and, of the chats named among, exactly rows,
// each its name, session, state and Herdr columns joined by a space ("*" matches any one). Rows of
// chats another step owns are not read; a name among that lists no row is the absence it asserts.
func cliRows(header string, among []string, rows ...string) func(answer) string {
	return func(got answer) string {
		lines := strings.Split(strings.TrimSuffix(got.Text, "\n"), "\n")
		// A sibling branch's chat may close between ls's scan and its inspection; ls warns above the header.
		for len(lines) > 1 {
			warned, isWarning := strings.CutPrefix(lines[0], "pfm chat ls: inspect ")
			if name, _, _ := strings.Cut(warned, ":"); !isWarning || slices.Contains(among, name) {
				break
			}
			lines = lines[1:]
		}
		var seen []string
		for _, line := range lines[1:] {
			if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "(") {
				continue
			}
			// The first column is the row's machine; the four after it are the chat's.
			fields := strings.Fields(line)
			if len(fields) < 5 {
				return fmt.Sprintf("row %q holds no machine and four columns", line)
			}
			fields = fields[1:]
			if slices.Contains(among, fields[0]) {
				seen = append(seen, strings.Join(fields[:4], " "))
			}
		}
		matched := len(seen) == len(rows) && got.Code == 0 && lines[0] == header
		for index := 0; matched && index < len(rows); index++ {
			want := strings.Fields(rows[index])
			for column, field := range strings.Fields(seen[index]) {
				matched = matched && (want[column] == "*" || want[column] == field)
			}
		}
		if !matched {
			return fmt.Sprintf("want code 0, header %q, rows %q among the chats %q; rows read %q", header, rows,
				among, seen)
		}
		return ""
	}
}
