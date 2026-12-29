package chatmemory

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// Each case is a scope as it may be found, an older pfm's or one a crash left half done, and every one ends split:
// the engine and the chat's own programs in one part, all else in the other, under limits of their own.
func TestAScopeIsSplitWhateverStateItIsIn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setUp func(*fakeHost)
		calls []string // to systemd, for the raised limit alone
	}{
		{"one limit for all", func(*fakeHost) {}, nil},
		{"parts made and no more", func(host *fakeHost) {
			host.write(scopeFiles(chatA)+"/chat/cgroup.procs", "")
			host.write("proc/103/cgroup", "0::"+manager+"/"+slice+"/"+chatA+"/chat\n")
		}, nil},
		{"split and not limited", func(host *fakeHost) {
			for _, pid := range []string{"100", "101", "102", "103", "104", "105"} {
				host.write("proc/"+pid+"/cgroup", "0::"+manager+"/"+slice+"/"+chatA+"/chat\n")
			}
			host.limited(chatA+"/chat", "max", "max")
			host.limited(chatA+"/jobs", "max", "max")
		}, nil},
		{"jobs forked while it is emptied", func(host *fakeHost) {
			for pid := 106; pid < 109; pid++ {
				host.forks = append(host.forks, running{
					pid: pid, parent: 103, argv: "fork", group: manager + "/" + slice + "/" + chatA,
					megabytes: pid,
				})
			}
		}, nil},
		{"a process ends under its move", func(host *fakeHost) {
			host.before = func(string) { host.end(105) }
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chat := append(herdrChat(100, "a"),
				running{pid: 104, parent: 102, argv: "crosschat watch", exe: ownCrosschat()},
				running{pid: 105, parent: 103, argv: "pfm", exe: "/work/bin/pfm"})
			for index := range chat {
				chat[index].group = manager + "/" + slice + "/" + chatA
			}
			host := newHost(t, 2, chat...)
			host.limited(chatA, "2147483648", "0")
			host.write(scopeFiles(chatA)+"/delegated", "")
			tc.setUp(host)
			calls := host.mustPass()
			raise := "SetUnitProperties " + chatA + " true 2 MemoryMax t 3221225472 MemorySwapMax t 0"
			if want := []string{
				"SetUnitProperties " + slice + " true 1 CPUWeight t 1000",
				raise,
			}; !slices.Equal(
				calls,
				want,
			) {
				t.Errorf("calls = %q, want %q", calls, want)
			}
			for pid, want := range map[int]string{100: "chat", 101: "chat", 104: "chat", 102: "jobs", 103: "jobs"} {
				if got := host.unit(pid); got != chatA+"/"+want {
					t.Errorf("pid %d is in %s, want %s", pid, got, want)
				}
			}
			if got := host.keeper.newcomers[chatA]; strings.HasPrefix(tc.name, "jobs forked") && got != 108<<20 {
				t.Errorf("the largest newcomer holds %d bytes, want the 108 MB of a fork", got)
			}
			for pid := 106; pid < 109 && strings.HasPrefix(tc.name, "jobs forked"); pid++ {
				if got := host.unit(pid); got != chatA+"/jobs" {
					t.Errorf("a fork, pid %d, is in %s", pid, got)
				}
			}
			if got := host.limits(chatA) + ", " + host.limits(chatA+"/jobs"); got != "3221225472 0, 2147483648 0" {
				t.Errorf("limits = %s, want 3 GB and its jobs 2 GB, no swap", got)
			}
			if calls := host.mustPass(); len(calls) != 0 {
				t.Errorf("a second pass called systemd: %q", calls)
			}
		})
	}
}

// A chat whose host lives but cannot be told is not an ended one: its engine is not moved among the jobs.
func TestAChatThatCannotBeToldIsNotSplitAsEnded(t *testing.T) {
	chat := herdrChat(100, "a")
	for index := range chat {
		chat[index].group = manager + "/" + slice + "/" + chatA
	}
	host := newHost(t, 2, chat...)
	host.limited(chatA, "2147483648", "0")
	environ := host.path("proc/100/environ")
	if err := os.Remove(environ); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(environ, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := host.pass(); err == nil {
		t.Fatal("Pass told nothing of a host it cannot read")
	}
	if got := host.unit(101); got != chatA {
		t.Errorf("the engine is in %s, want %s", got, chatA)
	}
}

// A new job goes to the jobs and a helper beside the engine, by the kernel alone.
func TestALaterProgramGoesToItsPart(t *testing.T) {
	host := newHost(t, 2, herdrChat(100, "a")...)
	host.mustPass()
	host.start(running{pid: 104, parent: 101, argv: "make", group: host.group(101)})
	host.start(running{pid: 105, parent: 103, argv: "pfm chat ls", exe: ownPfm(), group: host.group(103)})
	host.start(running{pid: 106, parent: 1, argv: "nobody's", group: host.group(101)})
	host.start(running{pid: 107, parent: 1, argv: "in its own group", group: host.group(103) + "/own"})
	if calls := host.mustPass(); len(calls) != 0 {
		t.Fatalf("systemd was called: %q", calls)
	}
	for pid, want := range map[int]string{104: "/jobs", 105: "/chat", 106: "/jobs", 107: "/jobs/own"} {
		if got := host.unit(pid); got != chatA+want {
			t.Errorf("pid %d is in %s, want %s", pid, got, chatA+want)
		}
	}
}

// Where a scope cannot be split it keeps the one limit, which is said once.
func TestAScopeThatCannotBeSplitKeepsOneLimit(t *testing.T) {
	host := newHost(t, 2, herdrChat(100, "a")...)
	host.noSplit = true
	want := chatA + " holds its jobs and its engine under one limit, so a job that passes it may take others with it: " +
		syscall.ENOENT.Error()
	for range 2 {
		if _, err := host.pass(); err == nil || err.Error() != want {
			t.Fatalf("Pass = %v, want %q", err, want)
		}
	}
	if got := strings.Count(host.log.String(), want); got != 1 {
		t.Fatalf("said %d times: %s", got, host.log.String())
	}
	if got := host.limits(chatA); got != "2147483648 0" {
		t.Fatalf("limits = %s, want the limit alone, without room", got)
	}
	host.start(running{pid: 104, parent: 102, argv: "later"})
	if _, err := host.pass(); err == nil || err.Error() != want {
		t.Fatalf("Pass = %v, want %q", err, want)
	}
	if got := partHolding(
		host.group(104),
		chatA,
	) + host.score(
		104,
	); !strings.HasPrefix(host.unit(104), chatA) ||
		got[len(got)-3:] != "500" {
		t.Fatalf("a later job is in %s with score %s", host.unit(104), host.score(104))
	}
}

func TestShareOfJobs(t *testing.T) {
	const mb, gb = 1 << 20, 1 << 30
	for _, tc := range []struct {
		name                        string
		limit, rest, held, newcomer uint64
		want                        uint64
	}{
		{"nothing beside them", 8 * gb, 0, 0, 0, 8 * gb},
		{"half the room taken", 8 * gb, 512 * mb, 0, 0, 8 * gb},
		{"one step more", 8 * gb, 513 * mb, 0, 0, 8*gb - mb},
		{"a wider room", 24 * gb, 2 * gb, 0, 0, 24*gb - 512*mb},
		{"whole steps", 8 * gb, 512*mb + 1, 0, 0, 8*gb - mb},
		{"under what they hold", 8 * gb, 3 * gb, 7 * gb, 0, 5*gb + 512*mb},
		{"the rest past it all", 8 * gb, 9 * gb, gb, 0, 0},
		{"a newcomer's memory", 8 * gb, 9 * gb, gb, 5 * gb, gb + mb},
		{"half of it a newcomer's", 8 * gb, 9 * gb, gb, 9 * gb / 2, 0},
		{"never past the limit", 8 * gb, 9 * gb, 10 * gb, 9 * gb, 8 * gb},
	} {
		if got := shareOfJobs(tc.limit, tc.rest, tc.held, tc.newcomer); got != tc.want {
			t.Errorf("%s: %d MB, want %d", tc.name, got/mb, tc.want/mb)
		}
	}
}

// What a job took before it was moved counts against the jobs, and is given back once it is freed.
func TestJobsMeetTheirLimitBeforeTheScope(t *testing.T) {
	host := newHost(t, 2, herdrChat(100, "a")...)
	host.mustPass()
	for _, step := range []struct {
		rest, cache int // MB
		want        string
	}{
		{1024, 0, "1610612736 0"}, {1024, 512, "2147483648 0"}, {1024, 0, "1610612736 0"}, {100, 0, "2147483648 0"},
	} {
		host.write(scopeFiles(chatA)+"/memory.current", strconv.Itoa((step.rest+300)<<20)+"\n")
		host.write(scopeFiles(chatA)+"/memory.stat",
			"active_file "+strconv.Itoa(step.cache<<20)+"\ninactive_file 0\nslab_reclaimable 0\n")
		host.write(scopeFiles(chatA+"/jobs")+"/memory.current", strconv.Itoa(300<<20)+"\n")
		if calls := host.mustPass(); len(calls) != 0 {
			t.Fatalf("systemd was called: %q", calls)
		}
		if got := host.limits(chatA + "/jobs"); got != step.want || host.limits(chatA) != "3221225472 0" {
			t.Fatalf("%d MB beside the jobs, %d of it cache: jobs %s, want %s", step.rest, step.cache, got, step.want)
		}
	}
}

// A lower limit reaches the jobs before the scope, a higher one the scope before the jobs: the scope is never the
// tighter of the two.
func TestTheScopeIsNeverTighterThanItsJobs(t *testing.T) {
	host := newHost(t, 8, herdrChat(100, "a")...)
	host.mustPass()
	var order []string
	host.before = func(call string) { order = append(order, call) }
	for _, step := range []struct {
		limitGB int
		want    []string
	}{
		{2, []string{"write memory.swap.max", "write memory.max", "SetUnitProperties"}},
		{8, []string{"SetUnitProperties", "write memory.swap.max", "write memory.max"}},
	} {
		order, host.keeper.Runtime.Config.Chat.MemoryLimitGB = nil, step.limitGB
		host.mustPass()
		if !slices.Equal(order, step.want) {
			t.Errorf("to %d GB: %q, want %q", step.limitGB, order, step.want)
		}
	}
}
