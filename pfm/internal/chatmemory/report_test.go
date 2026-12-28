package chatmemory

import (
	"context"
	"strings"
	"testing"
)

// killHost is a chat whose three jobs hold memory, seen once with its scope above half of 1 GB.
func killHost(t *testing.T) *fakeHost {
	t.Helper()
	chat := herdrChat(100, "a")
	chat[1].megabytes, chat[3].megabytes = 700, 400
	host := newHost(t, 1, append(chat,
		running{pid: 104, parent: 102, argv: "smaller", megabytes: 300},
		running{pid: 105, parent: 102, argv: "tiny", megabytes: 5},
	)...)
	host.keeper.Runtime.Config.Path = ""
	host.mustPass()
	host.memory(chatA, 900, 0)
	host.mustPass()
	host.log.Reset()
	return host
}

const (
	killedOne = "pfm: this chat's programs together went past the 1 GB memory limit, so the largest was stopped: "
	rerunOne  = ". The chat and its other programs go on. It will be stopped again if rerun unchanged: run it with less " +
		"memory, or in smaller parts. The limit is chat.memoryLimitGB in ."
	killedMany = "pfm: this chat's programs together went past the 1 GB memory limit, so the largest were stopped: "
	rerunMany  = ". The chat and its other programs go on. They will be stopped again if rerun unchanged: run them with less " +
		"memory, or in smaller parts. The limit is chat.memoryLimitGB in ."
	workerDied = "`worker --all` (pid 103, holding 0.4 GB)"
	unnamed    = "one that pfm could not name, gone before it was seen"
)

func TestKillIsNamedAsTheKernelRanks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		ended  []int
		kills  int
		passes int
		want   string // the log, "" for no word
	}{
		{"nothing killed, a job ended", []int{103}, 0, 2, ""},
		{"the largest job, not the larger engine", []int{103}, 1, 1, killedOne + workerDied + rerunOne},
		{"beside one that ended by itself", []int{103, 105}, 1, 1, killedOne + workerDied + rerunOne},
		{"two", []int{103, 104}, 2, 1, killedMany + workerDied + ", `smaller` (pid 104, holding 0.3 GB)" + rerunMany},
		{"a kill waits for its process to go", nil, 1, 1, ""},
		{"nobody is missing", nil, 1, 2, killedOne + unnamed + rerunOne},
		{"only a tiny one is missing", []int{105}, 1, 2, killedOne + unnamed + rerunOne},
		{"one named, one not", []int{103}, 2, 2, killedOne + workerDied + rerunOne + "|" + killedOne + unnamed + rerunOne},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := killHost(t)
			host.end(tc.ended...)
			host.memory(chatA, 300, tc.kills)
			for range tc.passes {
				host.mustPass()
			}
			var want string
			for _, text := range strings.Split(tc.want, "|") {
				if text != "" {
					want += "pfm internal chat-memory: chat a: " + text + "\n"
				}
			}
			if got := host.log.String(); got != want {
				t.Fatalf("log = %q\nwant  %q", got, want)
			}
			if got, want := host.alarm.String(), strings.ReplaceAll(
				want,
				"pfm internal chat-memory: ",
				"",
			); got != want {
				t.Fatalf("alarm = %q\nwant    %q", got, want)
			}
		})
	}
}

func TestNoLookBelowHalfTheLimit(t *testing.T) {
	for held, tight := range map[int]bool{512: false, 513: true} {
		host := newHost(t, 1, herdrChat(100, "a")...)
		host.mustPass()
		host.memory(chatA, held, 0)
		host.mustPass()
		if state := host.keeper.scopes[chatA]; host.keeper.tight != tight || (len(state.jobs) > 0) != tight {
			t.Errorf(
				"at %d MB of 1024: tight %t with %d jobs known, want %t",
				held,
				host.keeper.tight,
				len(state.jobs),
				tight,
			)
		}
	}
}

// Turning the limit off drops no kill the chat was not told of: a pass names and tells it, a service stopped
// right then tells it without waiting out the minute, and one started later still knows the limit it met.
func TestKillsNotToldAreToldWithTheLimitOff(t *testing.T) {
	const told = "seat:seat-a " + killedOne + workerDied + rerunOne
	kill := func(host *fakeHost) {
		host.end(103)
		host.memory(chatA, 300, 1)
	}
	off := func(keeper *Keeper) { keeper.Runtime.Config.Chat.MemoryLimitGB = 0 }
	for name, turnOff := range map[string]func(host *fakeHost){
		"the pass that lifts": func(host *fakeHost) {
			kill(host)
			off(host.keeper)
			host.mustPass()
		},
		"the service stopped within the minute": func(host *fakeHost) {
			host.keeper.scopes[chatA].last = host.clock.Now()
			kill(host)
			host.mustPass()
			off(host.keeper)
			host.keeper.leave(context.Background())
		},
		"a service started later": func(host *fakeHost) {
			host.keeper.State = host.path("chat-memory.json")
			host.keeper.scopes[chatA].last = host.clock.Now()
			kill(host)
			host.mustPass()
			host.keeper.keep()
			host.keeper = host.newKeeper(0)
			host.keeper.Runtime.Config.Path = ""
			host.keeper.State = host.path("chat-memory.json")
			host.keeper.start()
			host.keeper.fault(host.keeper.load())
			host.clock.Advance(tellInterval)
			host.mustPass()
		},
	} {
		t.Run(name, func(t *testing.T) {
			host := killHost(t)
			turnOff(host)
			host.keeper.settle(context.Background())
			if got := len(host.messages); got != 1 {
				t.Fatalf("%d messages, want 1; log %q", got, host.log.String())
			}
			if got := <-host.messages; got != told {
				t.Fatalf("message = %q\nwant      %q", got, told)
			}
		})
	}
}

// A scope made again keeps what its chat is owed, and counts the new one's kills from 0.
func TestARemadeScopeKeepsTheKillsOwed(t *testing.T) {
	host := killHost(t)
	host.memory(chatA, 900, 1) // counted, but the process is not gone yet
	host.mustPass()
	host.end(103)
	removeAll(t, host.path(scopeFiles(chatA)))
	for _, pid := range []string{"100", "101", "102", "104", "105"} {
		host.write("proc/"+pid+"/cgroup", "0::"+session+"\n")
	}
	host.mustPass()
	const prefix = "pfm internal chat-memory: chat a: "
	if got, want := host.alarm.String(), "chat a: "+killedOne+workerDied+rerunOne+"\n"; got != want {
		t.Fatalf("alarm = %q\nwant    %q", got, want)
	}
	host.memory(chatA, 900, 0)
	host.mustPass()
	host.log.Reset()
	host.end(104)
	host.memory(chatA, 300, 1)
	host.mustPass()
	want := prefix + killedOne + "`smaller` (pid 104, holding 0.3 GB)" + rerunOne + "\n"
	if got := host.log.String(); got != want {
		t.Fatalf("log = %q\nwant  %q", got, want)
	}
}
