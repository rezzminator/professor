package chatmemory

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestOneThatStaysIsKilledOnceAfterTheGrace(t *testing.T) {
	host := leftHost(t, 1, running{pid: 200, cwd: gone}, running{pid: 201, parent: 200, cwd: gone},
		running{pid: 300, cwd: gone}, running{pid: 400, cwd: gone})
	host.mustPass()
	if got := host.after(10 * time.Minute); got != "200:15 201:15 300:15 400:15" {
		t.Fatalf("sent %q", got)
	}
	host.end(200, 300) // what 200 started stays and is an orphan now
	host.write("proc/201/stat", strings.Replace(host.read("proc/201/stat"), " S 200 ", " S 1 ", 1))
	host.link("proc/400/cwd", kept) // it went on to work elsewhere
	for _, step := range []struct {
		after time.Duration
		want  string
	}{{9 * time.Second, ""}, {time.Second, "201:9"}, {time.Minute, ""}} {
		if got := host.after(step.after); got != step.want {
			t.Fatalf("%s later: sent %q, want %q", step.after, got, step.want)
		}
	}
}

// Each one's grace runs from its own SIGTERM, not from the start of the pass that sent it.
func TestTheGraceRunsFromTheSignal(t *testing.T) {
	host := leftHost(t, 1, running{pid: 200, cwd: gone}, running{pid: 900, cwd: gone})
	host.mustPass()
	host.kernel.OnSignal = func(pid int, _ syscall.Signal) error {
		if pid == 200 {
			host.clock.Advance(5 * time.Second)
		}
		return nil
	}
	if got := host.after(10 * time.Minute); got != "200:15 900:15" {
		t.Fatalf("sent %q", got)
	}
	host.kernel.OnSignal = nil
	for _, step := range []struct {
		after time.Duration
		want  string
	}{{9 * time.Second, ""}, {time.Second, "200:9 900:9"}} {
		if got := host.after(step.after); got != step.want {
			t.Fatalf("%s later: sent %q, want %q", step.after, got, step.want)
		}
	}
}

// One that had an owner again, or whose record is another scope's, waits its whole time anew.
func TestAStaleRecordStartsTheCountAnew(t *testing.T) {
	for name, stale := range map[string]func(host *fakeHost){
		"it was adopted for a while": func(host *fakeHost) {
			orphan := host.read("proc/200/stat")
			host.write("proc/200/stat", strings.Replace(orphan, " S 1 ", " S 100 ", 1))
			host.after(10 * time.Minute)
			host.write("proc/200/stat", orphan)
		},
		"the record is another scope's": func(host *fakeHost) {
			key := processKey{200, 2000}
			known := host.keeper.leftovers[key]
			known.scope, known.deleted = "pfmchat-1-1.scope", known.deleted.Add(-time.Hour)
			host.keeper.leftovers[key] = known
		},
	} {
		t.Run(name, func(t *testing.T) {
			host := leftHost(t, 1, running{pid: 200, cwd: gone})
			host.mustPass()
			stale(host)
			if got := host.after(sweepInterval); got != "" {
				t.Fatalf("sent %q at once, want none", got)
			}
			if got := host.after(10 * time.Minute); got != "200:15" {
				t.Fatalf("sent %q ten minutes on", got)
			}
		})
	}
}

// What changes between the look and the signal withholds it.
func TestWhatChangedBeforeTheSignalGetsNone(t *testing.T) {
	for name, change := range map[string]func(host *fakeHost){
		"the pid is another process": func(host *fakeHost) {
			host.write("proc/200/stat", strings.Replace(host.read("proc/200/stat"), " 2000 0", " 2001 0", 1))
		},
		"it works in a folder that is there": func(host *fakeHost) { host.link("proc/200/cwd", kept) },
		"it is no job of the scope":          func(host *fakeHost) { host.write("proc/200/cgroup", "0::"+session+"\n") },
		"it ended":                           func(host *fakeHost) { host.end(200) },
	} {
		t.Run(name, func(t *testing.T) {
			host := leftHost(t, 1, running{pid: 200, cwd: gone}, running{pid: 900, cwd: gone})
			host.mustPass()
			var opened []int
			host.kernel.OnOpen = func(pid int) error {
				if opened = append(opened, pid); pid == 200 {
					change(host)
				}
				return nil
			}
			if got := host.after(10 * time.Minute); got != "900:15" || !slices.Equal(opened, []int{200, 900}) {
				t.Fatalf("opened %v, sent %q, want both opened and only 900 told to end", opened, got)
			}
			if strings.Contains(host.log.String(), "pid 200 ") {
				t.Fatalf("an ending that was not is logged: %s", host.log.String())
			}
		})
	}
}

// The pid of one below is another process by the time its turn comes.
func TestAPidThatChangedHandsDuringTheSignalsGetsNone(t *testing.T) {
	host := leftHost(t, 1, running{pid: 200, cwd: gone}, running{pid: 201, parent: 200, cwd: gone},
		running{pid: 202, parent: 200, cwd: gone})
	host.mustPass()
	host.kernel.OnSignal = func(pid int, _ syscall.Signal) error {
		if pid == 200 {
			host.write("proc/201/stat", strings.Replace(host.read("proc/201/stat"), " 2010 0", " 2011 0", 1))
		}
		return nil
	}
	if got := host.after(10 * time.Minute); got != "200:15 202:15" {
		t.Fatalf("sent %q, want %q", got, "200:15 202:15")
	}
}

const (
	lineDeleted = `pid 200 ("tail", running for 27h56m20s in "/gone", deleted), left behind by chat a: ` +
		"nobody owns it and its working folder has been deleted for 10m0s or more\n"
	lineScratch = `pid 201 ("node", running for 51h46m30s in %q), left behind by chat z (` + overScope + "): " +
		"nobody owns it, its chat ended 24h0m0s or more ago and it works in a temporary folder\n"
)

// namedHost has one leftover for each rule, their command lines holding a secret. The host booted 100000 s before.
func namedHost(t *testing.T) *fakeHost {
	t.Helper()
	host := leftHost(t, 1,
		running{pid: 200, argv: "tail --token s3cret", group: livesJobs, cwd: gone},
		running{
			pid: 201, start: 1000, argv: "node --token s3cret", env: []string{ourMark(), "CROSSCHAT_CHAT=z"},
			cwd: scratch(),
		})
	host.write("proc/stat", "btime 1799900000\n")
	return host
}

func TestEachEndingIsLoggedWithoutItsArguments(t *testing.T) {
	host := namedHost(t)
	host.mustPass()
	host.after(10 * time.Minute)
	host.end(200)
	host.after(24*time.Hour - 10*time.Minute)
	want := "sent SIGTERM to " + lineDeleted + "sent SIGTERM to " + fmt.Sprintf(lineScratch, scratch())
	if got := host.alarm.String(); got != want {
		t.Fatalf("logged %q\nwant %q", got, want)
	}
	const says = "pfm internal chat-memory: "
	if got := host.log.String(); got != says+strings.Replace(want, "\nsent", "\n"+says+"sent", 1) {
		t.Fatalf("the journal got %q", got)
	}
}

func TestPreviewShowsWhatWouldEnd(t *testing.T) {
	host := namedHost(t)
	host.keeper.State = host.path("state.json")
	host.mustPass()
	host.keeper.keep()
	saved := strings.Replace(host.read("state.json"), "{", "{ ", 1) // as no save writes it
	host.write("state.json", saved)
	host.clock.Advance(10 * time.Minute)
	host.keeper = host.newKeeper(1)
	host.keeper.State, host.keeper.Preview = host.path("state.json"), true
	host.keeper.Runner, host.keeper.Groups.Write = previewRunner{&host.log}, previewWrite(&host.log)
	if code := host.keeper.run(context.Background(), true, func() (bool, error) { return false, nil }); code != 0 {
		t.Fatalf("run = %d: %s", code, host.log.String())
	}
	var ends []string
	for line := range strings.Lines(host.log.String()) {
		if strings.Contains(line, "would end ") {
			ends = append(ends, line)
		}
	}
	if want := []string{"pfm internal chat-memory: would end " + lineDeleted}; !slices.Equal(ends, want) {
		t.Fatalf("shown %q\nwant %q", ends, want)
	}
	if host.kernel.Opens != 0 || host.read("state.json") != saved {
		t.Fatalf(
			"a preview opened %d processes, state %s, before %s",
			host.kernel.Opens,
			host.read("state.json"),
			saved,
		)
	}
	if _, err := os.Stat(host.path("proc/200")); err != nil {
		t.Fatal(err)
	}
}
