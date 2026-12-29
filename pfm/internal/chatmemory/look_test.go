package chatmemory

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

// tear makes pids unreadable, so that a pass which reads one names it.
func (host *fakeHost) tear(pids ...int) {
	for _, pid := range pids {
		host.write(fmt.Sprintf("proc/%d/stat", pid), "torn\n")
	}
}

// torn is what is told of a pid made unreadable.
func torn(pid int) string { return fmt.Sprintf("read pid %d: malformed proc stat for pid %[1]d", pid) }

// becomes is one running another program, which is no birth.
func (host *fakeHost) becomes(one running) {
	host.start(one)
	host.born = nil
}

// named moves the time on by d, makes a pass and returns the torn processes it read.
func (host *fakeHost) named(d time.Duration) (pids []int) {
	host.t.Helper()
	host.clock.Advance(d)
	_, err := host.pass()
	if err == nil {
		return nil
	}
	for _, line := range strings.Split(err.Error(), "\n") {
		pid := 0
		if _, scanErr := fmt.Sscanf(line, "read pid %d: malformed", &pid); scanErr != nil {
			host.t.Fatalf("Pass = %v", err)
		}
		pids = append(pids, pid)
	}
	return pids
}

// settledHost is a host whose processes are all past their youth, its last read done, b's jobs from 300 on.
func settledHost(t *testing.T, jobs int) (host *fakeHost, pids []int) {
	t.Helper()
	processes := append(herdrChat(100, "a"), herdrChat(200, "b")...)
	for index := range jobs {
		pids = append(pids, 300+index)
		processes = append(processes, running{pid: 300 + index, parent: 202, argv: "job"})
	}
	host = newHost(t, 2, processes...)
	host.mustPass()
	host.clock.Advance(youngAge)
	host.mustPass()
	host.clock.Advance(time.Second)
	host.mustPass()
	return host, pids
}

// What makes the service cheap: a pass that finds nothing new reads no job at all, however many there are.
func TestAnIdlePassReadsNoJob(t *testing.T) {
	host, jobs := settledHost(t, 40)
	host.tear(jobs...)
	for _, step := range []struct {
		after time.Duration
		read  int
	}{{0, 0}, {time.Second, 0}, {19*time.Second - time.Second - 1, 0}, {1, 40}} { // 30 s after the first pass
		if got := host.named(step.after); len(got) != step.read {
			t.Fatalf("%s later: read %d jobs, want %d", step.after, len(got), step.read)
		}
		if len(host.calls) != 0 {
			t.Fatalf("%s later: calls %q", step.after, host.calls)
		}
	}
	host.named(time.Second)
	host.named(sweepInterval)
	once := ""
	for _, pid := range jobs {
		once += torn(pid) + "\n"
	}
	if told := host.alarm.String(); told != once {
		t.Fatalf("told in %d lines, want each of 40 jobs once", strings.Count(told, "\n"))
	}
}

func TestOnlyAChatAboveHalfItsLimitIsMeasured(t *testing.T) {
	for _, test := range []struct {
		held int
		want []int
	}{{1024, nil}, {1025, []int{102, 103}}} { // of 2048
		host, _ := settledHost(t, 2)
		host.memory(chatA, test.held, 0)
		host.tear(102, 103, 300, 301)
		if got := host.named(time.Second); !slices.Equal(got, test.want) {
			t.Fatalf("at %d MB read %v, want %v", test.held, got, test.want)
		}
	}
}

func TestANewbornIsPlacedInTheNextPass(t *testing.T) {
	host, _ := settledHost(t, 0)
	host.start(running{pid: 110, parent: 102, argv: "job"})
	host.start(running{pid: 111, parent: 110, argv: "short"})
	host.end(111)
	host.mustPass()
	if unit, score := host.unit(110), host.score(110); unit != chatA+"/jobs" || score != "500" {
		t.Fatalf("the newborn is in %s with score %s", unit, score)
	}
	host.tear(110, 111)
	host.write("proc/111/cgroup", "0::"+session+"\n")
	var ages []int // at which the newborn is read again, and the one that had ended never
	for age := 1; age <= 12; age++ {
		if got := host.named(time.Second); slices.Equal(got, []int{110}) {
			ages = append(ages, age)
		} else if got != nil {
			t.Fatalf("%d s old: read %v", age, got)
		}
	}
	if want := []int{1, 2, 4, 8, 10}; !slices.Equal(ages, want) {
		t.Fatalf("the newborn was read again at %v s, want %v", ages, want)
	}
}

// A young job costs one look at its stat file while it runs the program it did, and is read whole once it does not.
func TestAYoungJobIsReadWholeOnlyOnceItChanged(t *testing.T) {
	image := " 0 0 0 11 0 22" + strings.Repeat(" 0", 19) + " 33 0 0 44"
	for _, test := range []struct {
		name     string
		old, now string // what the stat file has
		read     bool   // whole, its status file with it
	}{
		{"the same", "", "", false},
		{"another program", " 22 ", " 23 ", true},
		{"another name", "(job)", "(jab)", true},
		{"another parent", " S 102 ", " S 101 ", true},
		{"a zombie", " S ", " Z ", true},
		{"a layout withheld", " 11 0 22 ", " 1 0 0 ", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			host, _ := settledHost(t, 0)
			host.start(running{pid: 110, parent: 102, argv: "job"})
			stat := strings.TrimSuffix(host.read("proc/110/stat"), " 0") + image
			host.write("proc/110/stat", stat+"\n")
			host.mustPass()
			host.write("proc/110/stat", strings.Replace(stat, test.old, test.now, 1)+"\n")
			host.write("proc/110/status", "torn\n")
			host.clock.Advance(time.Second)
			want := ""
			if test.read {
				want = fmt.Sprintf("read pid 110: read process identity for pid 110 from %s: missing Name field\n",
					host.path("proc/110/status"))
			}
			_, _ = host.pass() // what it met is told
			if told := host.alarm.String(); told != want {
				t.Fatalf("told %q, want %q", told, want)
			}
			if host.keeper.last.young[110].due.IsZero() {
				t.Fatal("the job is not young: nothing was to be read")
			}
		})
	}
}

// A program that starts another in its place is no birth: one that may become a chat's host or engine is read by
// each pass, any other while it is young, and in the next sweep.
func TestAProcessThatBecomesAnotherProgramIsSeen(t *testing.T) {
	seat := func(pid, parent int) running {
		return running{pid: pid, parent: parent, argv: "/opt/pfm internal seat-host seat-c", env: []string{ourMark()}}
	}
	t.Run("a pane's shell becomes a seat-host", func(t *testing.T) {
		host := newHost(
			t,
			2,
			running{pid: 50, parent: 1, argv: "herdr server"},
			running{pid: 51, parent: 50, argv: "zsh"},
		)
		host.mustPass()
		host.clock.Advance(youngAge)
		host.mustPass()
		host.becomes(seat(51, 50))
		host.mustPass()
		if got := host.unit(51); !strings.HasPrefix(got, "pfmchat-51-510.scope") {
			t.Fatalf("the seat-host is in %s", got)
		}
	})
	t.Run("a pane's shell becomes an engine", func(t *testing.T) {
		host := newHost(
			t,
			2,
			running{pid: 50, parent: 1, argv: "herdr server"},
			running{pid: 51, parent: 50, argv: "zsh"},
		)
		host.mustPass()
		host.clock.Advance(youngAge)
		host.mustPass()
		host.becomes(running{pid: 51, parent: 50, argv: "claude", env: []string{ourMark()}})
		host.clock.Advance(time.Second)
		host.mustPass()
		if got := host.unit(51); got != "pfmchat-51-510.scope/chat" {
			t.Fatalf("the engine is in %s", got)
		}
	})
	t.Run("a shell elsewhere becomes a seat-host", func(t *testing.T) {
		host := newHost(t, 2, running{pid: 60, parent: 1, argv: "zsh"})
		host.mustPass()
		host.clock.Advance(youngAge)
		host.mustPass()
		host.clock.Advance(time.Second)
		host.becomes(seat(60, 1))
		host.mustPass()
		if got := host.unit(60); got != "session-1.scope" {
			t.Fatalf("without a child it is in %s", got)
		}
		host.start(running{pid: 61, parent: 60, argv: "claude", env: []string{ourMark()}})
		host.mustPass()
		if got := host.unit(60) + " " + host.unit(61); strings.Count(got, "pfmchat-60-600.scope") != 2 {
			t.Fatalf("once its engine is born they are in %s", got)
		}
	})
	t.Run("a job becomes the engine", func(t *testing.T) {
		host := newHost(t, 2, seat(100, 1), running{pid: 101, parent: 100, argv: "sh"},
			running{pid: 102, parent: 101, argv: "sh"})
		host.mustPass()
		host.mustPass()
		host.clock.Advance(youngAge)
		host.mustPass()
		before := host.unit(102)
		host.becomes(running{pid: 102, parent: 101, argv: "claude", group: host.group(102), score: 500})
		host.mustPass()
		if got := before + " " + host.unit(102) + " " + host.score(102); got != chatA+"/jobs "+chatA+"/chat 0" {
			t.Fatalf("the engine went %s", got)
		}
	})
	for _, test := range []struct {
		name  string
		read  time.Duration // the age it was last read at
		age   time.Duration // the age of the next pass, its program another by then
		parts [2]string     // after that pass, after the next sweep
	}{
		{"a young job becomes a helper", youngAge - 2*time.Second, youngAge, [2]string{"/chat", "/chat"}},
		{"an old job becomes a helper", youngAge, youngAge + time.Second, [2]string{"/jobs", "/chat"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			host := newHost(t, 2, herdrChat(100, "a")...)
			host.mustPass()
			host.clock.Advance(test.read)
			host.mustPass()
			host.clock.Advance(test.age - test.read)
			host.becomes(
				running{pid: 103, parent: 102, argv: "pfm wait", exe: ownPfm(), group: host.group(103), score: 500},
			)
			host.mustPass()
			next := host.unit(103)
			host.clock.Advance(sweepInterval - test.age)
			host.mustPass()
			if got := [2]string{next, host.unit(103)}; got != [2]string{chatA + test.parts[0], chatA + test.parts[1]} {
				t.Fatalf("it is in %v, want the parts %v", got, test.parts)
			}
		})
	}
}

// What the process table alone cannot show in time makes the next pass read everything.
func TestWhatMakesAPassReadEverything(t *testing.T) {
	unreadable := errors.New("no loadavg")
	for name, change := range map[string]func(host *fakeHost){
		"a chat's host ended":   func(host *fakeHost) { host.end(100) },
		"a chat's engine ended": func(host *fakeHost) { host.end(101) },
		"a scope ended": func(host *fakeHost) {
			removeAll(host.t, host.path(scopeFiles(chatA)))
		},
		"a kill":           func(host *fakeHost) { host.memory(chatA, 0, 1) },
		"another limit":    func(host *fakeHost) { host.keeper.Runtime.Config.Chat.MemoryLimitGB = 4 },
		"no limit":         func(host *fakeHost) { host.keeper.Runtime.Config.Chat.MemoryLimitGB = 0 },
		"a clock set back": func(host *fakeHost) { host.clock.Fake = clock.NewFake(host.clock.Now().Add(-time.Hour)) },
		"births unknown": func(host *fakeHost) {
			host.keeper.born = func() ([]int, bool, error) { return nil, false, nil }
		},
		"births unreadable": func(host *fakeHost) {
			host.keeper.born = func() ([]int, bool, error) { return nil, true, unreadable }
		},
	} {
		t.Run(name, func(t *testing.T) {
			host, _ := settledHost(t, 1)
			host.tear(300)
			if got := host.named(time.Second); got != nil {
				t.Fatalf("read %v before the change", got)
			}
			change(host)
			_, _ = host.pass() // what it met is told
			told := strings.TrimPrefix(host.alarm.String(), unreadable.Error()+"\n")
			if told != torn(300)+"\n" {
				t.Fatalf("told %q, want every process read", told)
			}
		})
	}
}

func TestALimitChangedByHandIsPutBackAtTheSweep(t *testing.T) {
	host, _ := settledHost(t, 0)
	const ours = "3221225472 0"
	if got := host.limits(chatA); got != ours {
		t.Fatalf("limits %s, want %s", got, ours)
	}
	host.write(scopeFiles(chatA)+"/memory.max", "max\n")
	host.clock.Advance(sweepInterval - youngAge - time.Second - 1)
	host.mustPass()
	before := host.limits(chatA)
	host.clock.Advance(1)
	host.mustPass()
	if after := host.limits(chatA); before != "max 0" || after != ours {
		t.Fatalf("limits %s, then %s", before, after)
	}
}

// A record may outlive its process, one read in this pass too while systemd moves another scope: nothing is
// written to the pid's next holder.
func TestARecordNeverTouchesThePidsNextHolder(t *testing.T) {
	enter := func(keeper *Keeper, one *process) error { return keeper.enter(one, chatA, jobsPart) }
	score := func(keeper *Keeper, one *process) error { return keeper.score(one, 250) }
	const untouched = "session-1.scope 0"
	for _, door := range []struct {
		name string
		act  func(*Keeper, *process) error
		done string // where the same process is then, and its score
	}{{"enter", enter, "jobs 0"}, {"score", score, "session-1.scope 250"}} {
		for _, record := range []struct {
			name  string
			fresh bool // read in the last pass, not kept from an earlier one
		}{{"a kept record", false}, {"a record of this pass", true}} {
			for _, holder := range []struct {
				name  string
				start int
				same  bool
			}{{"the same process", 1030, true}, {"its pid's next holder", 9999, false}} {
				t.Run(door.name+", "+record.name+", "+holder.name, func(t *testing.T) {
					var host *fakeHost
					if record.fresh {
						host = newHost(t, 2, herdrChat(100, "a")...)
						host.mustPass()
					} else {
						host, _ = settledHost(t, 0)
					}
					one := host.keeper.last.table.processes[103]
					if one.fresh != record.fresh {
						t.Fatalf("fresh = %v, want %v", one.fresh, record.fresh)
					}
					host.becomes(running{pid: 103, parent: 102, start: holder.start, argv: "other"})
					if err := door.act(host.keeper, one); err != nil {
						t.Fatal(err)
					}
					want := untouched
					if holder.same {
						want = door.done
					}
					if got := strings.TrimPrefix(host.unit(103), chatA+"/") + " " + host.score(103); got != want {
						t.Fatalf("it is in %s, want %s", got, want)
					}
				})
			}
		}
	}
}

// What the rest of a scope holds in all is a bound on what of it stays: up to half its room nothing more is read.
func TestTheRestIsWeighedOnlyAboveHalfItsRoom(t *testing.T) {
	host := newHost(t, 2)
	for _, test := range []struct {
		rest uint64
		read bool
	}{{512 << 20, false}, {512<<20 + 1, true}} {
		has := held{}
		has.Held = 7<<20 + test.rest
		jobs := has.GroupMemory
		jobs.Held = 7 << 20
		has.jobs = &jobs
		limit, err := host.keeper.jobsLimit("pfmchat-1-1.scope", 2<<30, has) // whose files are not there
		if (err != nil) != test.read || !test.read && limit != 2<<30 {
			t.Fatalf("rest %d: limit %d, %v", test.rest, limit, err)
		}
	}
}
