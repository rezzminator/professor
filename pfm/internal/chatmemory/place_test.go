package chatmemory

import (
	"slices"
	"strings"
	"testing"
)

func TestScopeIsMadeWithEveryProperty(t *testing.T) {
	host := newHost(t, 2, herdrChat(100, "a")[:2]...)
	host.mustPass()
	want := "busctl --user call org.freedesktop.systemd1 /org/freedesktop/systemd1 org.freedesktop.systemd1.Manager " +
		"StartTransientUnit ssa(sv)a(sa(sv)) pfmchat-100-1000.scope fail 9 Delegate b true PIDs au 2 100 101 " +
		"Slice s pfmchats.slice OOMPolicy s continue MemoryMax t 3221225472 MemorySwapMax t 0 CPUWeight t 100 " +
		"TasksMax t 18446744073709551615 CollectMode s inactive-or-failed 0"
	if got := strings.Join(host.runner.Calls()[0].Argv, " "); got != want {
		t.Fatalf("made with\n%s\nwant\n%s", got, want)
	}
	const log = "pfm internal chat-memory: chat a: 2 processes in pfmchat-100-1000.scope, limit 2 GB; what a process held " +
		"before this move stays charged to its old group, so only its growth from now on counts\n"
	if host.log.String() != log {
		t.Fatalf("log = %q, want %q", host.log.String(), log)
	}
}

// Each case is one way systemd or the host answers a move.
func TestMoveMeetsWhatSystemdAnswers(t *testing.T) {
	start := "StartTransientUnit " + chatA + " "
	attach := "AttachProcessesToUnit " + chatA
	for _, tc := range []struct {
		name  string
		setUp func(*fakeHost)
		calls []string
		fault string
	}{
		{"before 253", func(host *fakeHost) { host.noPolicy = true }, []string{"StartTransientUnit with OOMPolicy", start + "100,101,102,103"}, ""},
		{"a process ends under the call", func(host *fakeHost) {
			host.before = func(string) { host.end(103) }
		}, []string{start + "100,101,102,103", start + "100,101,102"}, ""},
		{"the move takes a while", func(host *fakeHost) { host.slow = 3 }, []string{start + "100,101,102,103"}, ""},
		{
			"the move never comes", func(host *fakeHost) { host.slow = -1 },
			[]string{start + "100,101,102,103"},
			"chat a is not limited: systemd took the move into " + chatA + ", but 4 processes, pid 100 the first, are not in it: context deadline exceeded",
		},
		{"a scope that takes nobody in", func(host *fakeHost) {
			host.limited(chatA, "28991029248", "0")
		}, []string{attach}, "chat a is not limited: busctl exited 1: Call failed: Process migration not available on non-delegated units."},
		{"no memory controller", func(host *fakeHost) {
			host.write(scopeFiles(chatA)+"/delegated", "")
		}, []string{attach + " 100,101,102,103"}, "the kernel counts no memory for " + chatA + ": "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := newHost(t, 24, herdrChat(100, "a")...)
			tc.setUp(host)
			calls, err := host.pass()
			calls = slices.DeleteFunc(
				calls,
				func(call string) bool { return strings.HasPrefix(call, "SetUnitProperties "+slice) },
			)
			if !slices.Equal(calls, tc.calls) {
				t.Errorf("calls = %q, want %q", calls, tc.calls)
			}
			if tc.fault == "" && err != nil ||
				tc.fault != "" && (err == nil || !strings.HasPrefix(err.Error(), tc.fault)) {
				t.Errorf("err = %v, want %q", err, tc.fault)
			}
			if tc.fault == "" && host.unit(100)+" "+host.unit(102) != chatA+"/chat "+chatA+"/jobs" {
				t.Errorf("the seat-host is in %s, a job in %s", host.unit(100), host.unit(102))
			}
		})
	}
}

// What a Herdr server or a login shell runs for several chats never counts against the chat it came from.
func TestCarrierLeavesAChatsScope(t *testing.T) {
	inside := manager + "/" + slice + "/" + chatA
	chat := herdrChat(100, "a")
	for index := range chat {
		chat[index].group = inside
	}
	host := newHost(t, 24, append(
		chat,
		running{pid: 50, parent: 102, argv: "/opt/herdr server", group: inside, score: 500},
		running{pid: 51, parent: 50, argv: "zsh", group: inside, score: 500},
		running{
			pid:    60,
			parent: 51,
			argv:   "/opt/pfm internal seat-host seat-b",
			env:    []string{ourMark()},
			group:  inside,
			score:  500,
		},
	)...)
	host.limited(chatA, "25769803776", "0")
	host.write(scopeFiles(chatA)+"/delegated", "")
	host.mustPass()
	for pid, want := range map[int]string{
		50: "pfmshared-50-500.scope", 51: "pfmshared-50-500.scope", 60: "pfmchat-60-600.scope/chat", 103: chatA + "/jobs",
	} {
		if got := host.unit(pid); got != want {
			t.Errorf("pid %d is in %s, want %s", pid, got, want)
		}
	}
	if limit := host.read(scopeFiles("pfmshared-50-500.scope") + "/memory.max"); limit != "max" {
		t.Errorf("the shared scope is limited to %s", limit)
	}
	for pid, want := range map[int]string{50: "0", 51: "0", 60: "0", 103: "500"} {
		if got := host.score(pid); got != want {
			t.Errorf("pid %d scores %s, want %s", pid, got, want)
		}
	}
}

// A chat the MCP service started leaves that service whole, a straggler born there before the move too, while
// what sits in another unit stays there.
func TestChatLeavesTheUnitItWasStartedIn(t *testing.T) {
	const service = manager + "/app.slice/pfm-mcp.service"
	chat := herdrChat(100, "a")
	for index := range chat {
		chat[index].group = service
	}
	host := newHost(
		t,
		1,
		append(chat, running{pid: 104, parent: 102, argv: "aside", group: manager + "/app.slice/other.service"})...)
	host.mustPass()
	host.start(running{pid: 105, parent: 102, argv: "straggler", group: service})
	host.start(running{pid: 106, parent: 102, argv: "strayed", group: manager + "/" + slice + "/pfmchat-7-70.scope"})
	host.mustPass()
	for pid, want := range map[int]string{
		100: chatA + "/chat", 103: chatA + "/jobs", 104: "other.service", 105: chatA + "/jobs", 106: chatA + "/jobs",
	} {
		if got := host.unit(pid); got != want {
			t.Errorf("pid %d is in %s, want %s", pid, got, want)
		}
	}
}
