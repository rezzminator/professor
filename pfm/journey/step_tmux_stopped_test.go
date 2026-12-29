//go:build journey

package journey

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/journey/harness"
)

// tmuxStopped: beside the restart chain's two live Herdr chats the owner starts a tmux-hosted chat
// (`pfm chat new --name {held}`) and stops its tmux server (kill -STOP). The picker still draws within
// its bound, both healthy chats counted live, and once left prints its warning about the stopped
// server naming kill -CONT; claude typed in a plain terminal still launches, in tmux (no Herdr server
// runs), its placement record naming the server that did not answer. After kill -CONT no tmux client
// is left hanging and the typed chat is the one live chat on its socket.
func tmuxStopped(c *harness.Ctx, s State) State {
	held := c.Unique("held")
	term := c.Terminal("tmux-stopped")
	term.WaitFor(prompt)
	command := "mkdir -p ~/work/" + held + " && cd ~/work/" + held + " && pfm chat new --name " + held + " hello"
	if code := shellRun(term, "new-"+held, command); code != 0 {
		c.Failf("%s exited %d:\n%s", command, code, term.Screen())
	}
	c.Cleanup(func() {
		if r := c.Read("pfm", "chat", "end", held); r.Code != 0 {
			c.Logf("teardown: pfm chat end %s exited %d: %s%s", held, r.Code, r.Stdout, r.Stderr)
		}
	})
	server, socket := 0, ""
	c.Poll("the tmux server of "+held, func() (bool, string) {
		for pid, p := range processes(c) {
			if f := strings.Fields(p.Args); len(f) > 3 && filepath.Base(f[0]) == "tmux" && f[1] == "-S" &&
				f[3] == "new-session" && strings.Contains(p.Args, " -n "+held+" ") {
				server, socket = pid, f[2]
			}
		}
		return server != 0, "no tmux server names its window " + held
	})
	// macOS's theme follower may run while the server is stopped: it reports the server it could not ask.
	c.Expect("read tmux server pid on " + filepath.Base(socket) + ": tmux server did not answer")
	resume := func() {
		if r := c.Read("kill", "-CONT", fmt.Sprint(server)); r.Code != 0 {
			c.Logf("teardown: kill -CONT %d exited %d: %s", server, r.Code, r.Stderr)
		}
	}
	c.Cleanup(resume)
	// The service manager's jobs inherit nothing from the typed commands, and theme sync holds the
	// lock a launch waits for while it asks this server, itself held up by a name sync that asks it:
	// they take the same assignment, and a run started before they did is waited out while the server
	// still answers.
	exact := exactBound + socket
	exactServiceBounds(c, exact)
	c.Poll("the name-sync and schedule runs older than the assignment to end", func() (bool, string) {
		running := jobsRunning(c)
		return running == "", running
	})
	if code := shellRun(term, "stop-"+held, fmt.Sprintf("clear && kill -STOP %d", server)); code != 0 {
		c.Failf("kill -STOP %d exited %d", server, code)
	}
	term.Type("clear && " + exact + " pfm\r")
	term.WaitFor("New chat")
	term.WaitFor(fmt.Sprintf("● %d Claude", len(s.Chats)))
	// The picker opens on the cached fleet; its warnings come from its own probe, the first refresh.
	term.WaitScreen("the picker's first refresh landed", func(screen string) bool {
		return !strings.Contains(screen, "⟳ refreshing")
	})
	term.Press(harness.Esc)
	want := "pfm: tmux probe warning: " + filepath.Base(socket) + ": could not read this tmux server: "
	term.WaitScreen("the picker's warning naming kill -CONT", func(screen string) bool {
		flat := unwrapped(screen)
		return strings.Contains(flat, want) && strings.Contains(flat, ": resume it with kill -CONT {pid}")
	})
	// The caller read fails on the stopped server; with no Herdr server running the terminal's own
	// chat is still born, in tmux, and the placement record names the read that failed.
	typed := State{Home: s.Home, Term: "tmux-stopped-claude", Project: filepath.Join(s.Home, "work", "demo")}
	launched := c.Terminal(typed.Term)
	launched.WaitFor(prompt)
	c.Cleanup(func() {
		resume() // stopPlainChat asks every tmux server
		stopPlainChat(c, &typed, launched)
	})
	launched.Type("cd $HOME/work/demo && " + exact + " claude\r")
	launched.WaitFor("❯")
	own := attached(c, launched)
	wantErr := "look up the caller: read tmux panes on " + socket + ": tmux server did not answer within 2s: " + socket
	c.Poll("the placement record of claude typed beside the stopped server", func() (bool, string) {
		from, to := c.Window()
		var seen []string
		for _, record := range activity(c, from, to) {
			var placement struct {
				Msg, Door, Chosen string
				CallerErr         string `json:"caller_err"`
			}
			if json.Unmarshal([]byte(record), &placement) != nil || placement.Msg != "chat.placement" ||
				placement.Door != "hook.launch" {
				continue
			}
			if placement.Chosen == "tmux" && placement.CallerErr == wantErr {
				return true, ""
			}
			seen = append(seen, fmt.Sprintf("chosen %q caller_err %q", placement.Chosen, placement.CallerErr))
		}
		return false, fmt.Sprintf("want chosen \"tmux\" caller_err %q; hook.launch placements: %v", wantErr, seen)
	})
	if code := shellRun(term, "cont-"+held, fmt.Sprintf("clear && kill -CONT %d", server)); code != 0 {
		c.Failf("kill -CONT %d exited %d", server, code)
	}
	c.Poll("no tmux client left hanging", func() (bool, string) {
		var clients []string
		for pid, p := range processes(c) {
			if f := strings.Fields(p.Args); len(f) > 1 && filepath.Base(f[0]) == "tmux" &&
				!strings.Contains(p.Args, " new-session -d ") && !strings.Contains(p.Args, own) {
				clients = append(clients, fmt.Sprintf("%d %s", pid, p.Args))
			}
		}
		return len(clients) == 0, fmt.Sprintf("clients %v", clients)
	})
	typed = plainClaudeLive(c, typed, own)
	return s
}

// exactBound, before the stopped server's socket path, keeps the released pfm's own bound on a call to
// that server for one command (clock.BoundTo): it answers nobody, so the bound this step is about must
// fire. Every other bound stays at the test build's floor, so no healthy call is cut on a slow machine.
const exactBound = "PFM_TEST_BOUND_EXACT="

// unwrapped is a screen with its line breaks taken out, so a line the terminal wrapped reads whole.
func unwrapped(screen string) string { return strings.ReplaceAll(screen, "\n", "") }
