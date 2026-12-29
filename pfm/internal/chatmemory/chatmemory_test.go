package chatmemory

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestPassSaysWhereItCannotLook(t *testing.T) {
	for _, tc := range []struct{ name, remove, want string }{
		{"no cgroup v2", "groups/cgroup.controllers", "no cgroup v2 on this host: stat {root}/groups/cgroup.controllers: no such file or directory"},
		{"no user manager", "groups" + manager, "no systemd user manager runs for uid 1000: open {root}/groups" + manager + ": no such file or directory"},
		{"no process table", "proc", "open proc root {root}/proc: gather: proc root does not exist: stat {root}/proc: no such file or directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := newHost(t, 24, herdrChat(100, "a")...)
			removeAll(t, host.path(tc.remove))
			want := strings.ReplaceAll(tc.want, "{root}", host.path(""))
			for range 2 { // told once while it lasts
				if calls, err := host.pass(); err == nil || err.Error() != want || len(calls) != 0 {
					t.Fatalf("Pass = %q, %v, want %q and no call", calls, err, want)
				}
			}
			if got := host.log.String(); got != "pfm internal chat-memory: "+want+"\n" {
				t.Fatalf("log = %q, want %q once", got, want)
			}
			if _, err := host.held(); err == nil || err.Error() != want {
				t.Fatalf("ChatsHeld = %v, want %q", err, want)
			}
		})
	}
}

func TestOnlyTouchesOneChat(t *testing.T) {
	host := newHost(t, 1, append(herdrChat(100, "a"), herdrChat(200, "b")...)...)
	host.keeper.Only = 200
	host.mustPass()
	if got := host.unit(100) + " " + host.unit(200); got != "session-1.scope pfmchat-200-2000.scope/chat" {
		t.Fatalf("groups = %s, want chat b alone moved", got)
	}
	if got := host.score(103) + " " + host.score(203); got != "0 500" {
		t.Fatalf("scores = %s, want chat b's alone", got)
	}
	host.keeper.Only = 0
	host.mustPass()
	host.keeper.Only, host.keeper.Runtime.Config.Chat.MemoryLimitGB = 200, 0
	host.mustPass()
	const chatB = "pfmchat-200-2000.scope"
	if got := host.limits(chatA) + ", " + host.limits(chatA+"/jobs") + ", " + host.limits(chatB) + ", " +
		host.limits(chatB+"/jobs"); got != "2147483648 0, 1073741824 0, max max, max max" {
		t.Fatalf("limits = %s, want chat b's alone lifted", got)
	}
	host.keeper.Only, host.keeper.Runtime.Config.Chat.MemoryLimitGB = 103, 1
	if calls, err := host.pass(); err == nil || err.Error() != "pid 103 hosts no live chat of this install" ||
		len(calls) != 0 {
		t.Fatalf("a pid that hosts no chat: %q, %v", calls, err)
	}
}

func TestEntryRefusesWhatItDoesNotKnow(t *testing.T) {
	for _, args := range [][]string{{"more"}, {"--only", "x"}, {"--only", "-1"}, {"--only", "0"}, {"--what"}} {
		var said strings.Builder
		if code := Entry(args, io.Discard, &said, newHost(t, 1).keeper.Runtime, nil, &paths.MapEnv{}); code != 2 {
			t.Errorf("%q answered %d, want 2: %s", args, code, said.String())
		}
	}
}

func TestRunLeavesForAReplacedProgram(t *testing.T) {
	host := newHost(t, 1, herdrChat(100, "a")...)
	looks := 0
	replaced := func() (bool, error) { looks++; return looks == 3, nil }
	before := host.clock.Now()
	if code := host.keeper.run(
		context.Background(),
		false,
		replaced,
	); code != 75 ||
		host.clock.Now().Sub(before) < 2*restInterval {
		t.Fatalf("run = %d after %s, want 75 after two rests", code, host.clock.Now().Sub(before))
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if code := host.keeper.run(ended, false, func() (bool, error) { return false, nil }); code != 0 {
		t.Fatalf("an ended run = %d, want 0", code)
	}
	host.log.Reset()
	host.keeper.Runtime.Config.Chat.MemoryLimitGB = 0
	if code := host.keeper.run(
		context.Background(),
		true,
		replaced,
	); code != 0 ||
		host.log.String() != "pfm internal chat-memory: chat.memoryLimitGB is not set: no chat is limited\n" {
		t.Fatalf("one pass with no limit = %d, %q", code, host.log.String())
	}
	host.keeper.Runtime.Config.Chat.MemoryLimitGB = 1
	host.keeper.Only = 1
	if code := host.keeper.run(context.Background(), true, replaced); code != 1 {
		t.Fatalf("one failed pass = %d, want 1", code)
	}
}
