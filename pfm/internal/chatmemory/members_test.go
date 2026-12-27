package chatmemory

import (
	"maps"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestPassPutsEveryChatInItsOwnScope(t *testing.T) {
	theirs := paths.EnvInstallMark + "=another"
	processes := append(
		herdrChat(100, "a"),
		// Under chat a: put aside on purpose, moved by the host's spill service, a probe of another install.
		running{pid: 104, parent: 102, argv: "aside", group: manager + "/app.slice/run-1.service"},
		running{pid: 105, parent: 102, argv: "spilled", group: "/user.slice/user-1000.slice/interactive-spill-9.scope"},
		running{pid: 106, parent: 102, argv: "tmux -L cc-1-2-3 new", name: "tmux: server", env: []string{theirs}},
		running{pid: 107, parent: 106, argv: "claude", env: []string{theirs}},
		running{pid: 108, parent: 102, argv: "tmux -L cc-1-2-3 attach", name: "tmux: client"},
		// Orphans of chat a, by its ledger's process, by crosschat's chat, by its pane; the last older than it.
		running{pid: 110, parent: 1, argv: "served", env: []string{"PFM_COST_LEDGER_PID=100"}},
		running{pid: 111, parent: 90, argv: "called", env: []string{"CROSSCHAT_CHAT=a"}},
		running{pid: 112, parent: 111, argv: "under"},
		running{
			pid:    113,
			parent: 1,
			argv:   "paned",
			env:    []string{"HERDR_SOCKET_PATH=/run/herdr.sock", "HERDR_PANE_ID=pane-a"},
		},
		running{
			pid:    114,
			parent: 1,
			start:  999,
			argv:   "older",
			env:    []string{"HERDR_SOCKET_PATH=/run/herdr.sock", "HERDR_PANE_ID=pane-a"},
		},
		running{pid: 115, parent: 1, start: 999, argv: "pid-reused", env: []string{"PFM_COST_LEDGER_PID=100"}},
		running{pid: 116, parent: 1, argv: "nobody's", env: []string{"CROSSCHAT_CHAT=z"}},
		running{pid: 90, parent: 1, argv: "/lib/systemd/systemd --user"},
		// A tmux chat, whose server was started from chat a and says so.
		running{
			pid:    200,
			parent: 1,
			argv:   "/usr/bin/tmux -S /tmp/cx-1-2-3 new",
			name:   "tmux: server",
			env:    []string{ourMark(), "CROSSCHAT_CHAT=a"},
		},
		running{pid: 201, parent: 200, argv: "sh -c codex", env: []string{ourMark()}},
		running{
			pid:    202,
			parent: 201,
			argv:   "codex",
			env:    []string{ourMark(), "CROSSCHAT_CHAT=b", "TMUX=/tmp/cx-1-2-3,200,0", "TMUX_PANE=%0"},
		},
		running{pid: 203, parent: 202, argv: "worker"},
		running{pid: 204, parent: 1, argv: "paned", env: []string{"TMUX=/tmp/cx-1-2-3,200,0", "TMUX_PANE=%0"}},
		// A turn crosschat runs without a terminal, and crosschat's own service in an engine.
		running{pid: 300, parent: 1, argv: "/opt/crosschat schedule"},
		running{pid: 301, parent: 300, argv: "opencode run hello", env: []string{ourMark(), "CROSSCHAT_CHAT=c"}},
		running{pid: 302, parent: 301, argv: "worker"},
		// Nobody's to touch: a chat server without a mark, a private tmux, another user's process.
		running{pid: 400, parent: 1, argv: "tmux -L cc-9-9-9 new", name: "tmux: server", exe: seatHome + "/bin/tmux"},
		running{pid: 401, parent: 400, argv: "claude", exe: seatHome + "/bin/claude"},
		running{pid: 410, parent: 1, argv: "tmux -L work new", name: "tmux: server", env: []string{ourMark()}},
		running{pid: 420, parent: 101, argv: "sudo", uid: 1},
	)
	host := newHost(t, 24, processes...)
	host.mustPass()
	want := map[string][]int{
		chatA + "/chat":               {100, 101},
		chatA + "/jobs":               {102, 103, 105, 106, 107, 108, 110, 111, 112, 113},
		"pfmchat-200-2000.scope/chat": {200, 201, 202},
		"pfmchat-200-2000.scope/jobs": {203, 204},
		"pfmchat-301-3010.scope/chat": {301},
		"pfmchat-301-3010.scope/jobs": {302},
		"session-1.scope":             {114, 115, 116, 300, 400, 401, 410, 420, 90},
		"run-1.service":               {104},
	}
	got := map[string][]int{}
	for _, one := range processes {
		unit := host.unit(one.pid)
		got[unit] = append(got[unit], one.pid)
	}
	for unit := range got {
		slices.Sort(got[unit])
	}
	slices.Sort(want["session-1.scope"])
	if !maps.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("groups = %v, want %v\nlog: %s", got, want, host.log.String())
	}
	for _, unit := range []string{chatA, "pfmchat-200-2000.scope", "pfmchat-301-3010.scope"} {
		if got := host.limits(unit) + ", " + host.limits(unit+"/jobs"); got != "28991029248 0, 25769803776 0" {
			t.Errorf("%s memory.max and swap.max = %s, want 27 GB, its jobs 24 GB, no swap", unit, got)
		}
	}
	if weight := host.read(scopeFiles("") + "cpu.weight"); weight != "1000" {
		t.Errorf("%s weighs %s, want 1000", slice, weight)
	}
	if calls := host.mustPass(); len(calls) != 0 {
		t.Fatalf("a pass over chats in place called systemd: %q", calls)
	}
	// Pulled out again by a stale move, and a new child of what is outside.
	host.write("proc/103/cgroup", "0::/user.slice/user-1000.slice/interactive-spill-103.scope\n")
	if calls := host.mustPass(); !slices.Equal(calls, []string{"AttachProcessesToUnit " + chatA + "/jobs 103"}) {
		t.Fatalf("calls = %q, want 103 put back", calls)
	}
}
