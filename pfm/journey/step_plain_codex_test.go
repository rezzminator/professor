//go:build journey

package journey

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/journey/harness"
)

// plainCodex: in a plain terminal the owner goes to the demo project and types cx, pfm's command for
// a Codex chat in a tmux server of its own; the fake Codex's composer comes up, and pfm lists it as the
// one live Codex chat on that socket, run by one engine. From a second terminal he reloads it with a
// follow-up (`pfm chat reload --then`): a new Codex resumes the thread in the same terminal, and the
// follow-up reaches it once and is answered. Before that, a message sent to the fresh chat reaches it over its
// app server, nothing typed into its terminal. When the branch's subtree ends, failed or not, the chat
// is ended and no engine of it is left.
func plainCodex(c *harness.Ctx, s State) State {
	s.Term, s.Project = "plain-codex", filepath.Join(s.Home, "work", "demo")
	term := c.Terminal(s.Term)
	term.WaitFor(prompt)
	c.Cleanup(func() { stopPlainChat(c, &s, term) })
	term.Type("cd $HOME/work/demo && cx\r")
	term.WaitFor("Ask Codex to do anything")
	socket := attached(c, term)
	c.Poll("one live Codex chat on tmux socket "+socket+" with one engine", func() (bool, string) {
		rows, listed := liveChats(c, socket)
		var pids []int
		for _, id := range listed {
			for pid, session := range engines(processes(c)) {
				if session == id {
					pids = append(pids, pid)
				}
			}
		}
		seen := fmt.Sprintf("chats %v (listed %v), engines %v", rows, listed, pids)
		if len(listed) != 1 || rows[listed[0]][0] != "live-codex" || len(pids) != 1 {
			return false, seen
		}
		s.Chat = Chat{Session: listed[0], Engine: pids[0]}
		return true, seen
	})
	cli := c.Terminal(s.Term + "-cli")
	cli.WaitFor(prompt)
	pong := c.Unique("fresh-pong")
	message := "answer the fresh chat " + directive(turnStep(pong))
	command := "pfm chat call --allow-unsigned " + s.Chat.Session + " '" + message + "'"
	if shellRun(cli, "call", command) != 0 {
		c.Failf("%s exited non-zero, want 0", command)
	}
	term.WaitFor("⏺ " + pong)
	screen := gather.CodexScreenOf(procTable(c), s.Chat.Engine)
	if screen == 0 {
		c.Failf("the Codex chat's engine %d has no screen on an app server of its own", s.Chat.Engine)
	}
	typed := s.Home + "/.local/share/journey/record/typed-" + strconv.Itoa(screen)
	if got := c.Read("cat", typed); got.Code == 0 {
		c.Failf("the fresh chat's terminal was typed %q to deliver a message, want nothing typed", got.Stdout)
	}
	queued := s.Home + "/.local/share/journey/record/queued-" + s.Chat.Session
	if got := c.Read("cat", queued); got.Code == 0 {
		c.Failf("the message went by codex queue (%q), want the app server's turn/start", got.Stdout)
	}
	prompts := codexPrompts(c, s.Chat.Session)
	if n := len(
		slices.DeleteFunc(slices.Clone(prompts), func(p string) bool { return !strings.Contains(p, pong) }),
	); n != 1 {
		c.Failf("the message reached the thread %d times, want once: %q", n, prompts)
	}
	reply := c.Unique("then-pong")
	then := "the reborn thread answers this follow-up " + directive(turnStep(reply))
	if command := "pfm chat reload --sock " + socket + " --then '" + then + "'"; shellRun(cli, "reload", command) != 0 {
		c.Failf("%s exited non-zero, want 0", command)
	}
	c.Poll("a new Codex engine for thread "+s.Chat.Session, func() (bool, string) {
		pid := liveEngine(c, s.Chat.Session)
		return pid != 0 && pid != s.Chat.Engine, fmt.Sprintf("engine %d, before %d", pid, s.Chat.Engine)
	})
	c.Poll("pfm's reload run on "+socket+" done", func() (bool, string) {
		run := reloadRun(c, s)
		return run == "", run
	})
	c.Poll("the --then text once among thread "+s.Chat.Session+"'s prompts", func() (bool, string) {
		got := codexPrompts(c, s.Chat.Session)
		n := len(slices.DeleteFunc(slices.Clone(got), func(p string) bool { return p != then }))
		return n == 1, fmt.Sprintf("prompts %q", got)
	})
	term.WaitFor("⏺ " + reply)
	s.Chat.Engine = liveEngine(c, s.Chat.Session)
	return s
}

// codexPrompts is every user message of the Codex thread's rollout, in order.
func codexPrompts(c *harness.Ctx, thread string) []string {
	out := read(c, "sh", "-c", `for f in "$HOME"/.codex/sessions/*/*/*/rollout-*-"$1".jsonl; `+
		`do [ -f "$f" ] && readlink -f "$f"; done | sort -u`, "sh", thread)
	paths := strings.Fields(out)
	if len(paths) != 1 {
		c.Failf("thread %s has rollouts %q, want one", thread, paths)
	}
	var texts []string
	for _, line := range strings.Split(read(c, "cat", paths[0]), "\n") {
		var record struct {
			Payload struct {
				Type    string `json:"type"`
				Role    string `json:"role"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"payload"`
		}
		if json.Unmarshal([]byte(line), &record) != nil || record.Payload.Type != "message" ||
			record.Payload.Role != "user" {
			continue
		}
		for _, part := range record.Payload.Content {
			if part.Type == "input_text" {
				texts = append(texts, part.Text)
			}
		}
	}
	return texts
}

// plainCodexEnd: the owner types /exit in the Codex chat; its composer leaves the screen and the
// terminal's shell, which the chat never owned, draws its prompt again. No live row, engine or tmux
// process of the chat is left.
func plainCodexEnd(c *harness.Ctx, s State) State {
	term := c.Terminal(s.Term)
	socket := attached(c, term)
	screen := gather.CodexScreenOf(procTable(c), s.Chat.Engine)
	term.Type("/exit\r")
	term.WaitGone("Ask Codex to do anything")
	// The presence beside "nothing typed" above: what the owner does type is recorded.
	typed := s.Home + "/.local/share/journey/record/typed-" + strconv.Itoa(screen)
	if got := read(c, "cat", typed); !strings.Contains(got, "/exit") {
		c.Failf("the screen %d recorded %q typed, want the /exit", screen, got)
	}
	plainGone(c, s, term, socket)
	return s
}
