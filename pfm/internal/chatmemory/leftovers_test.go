package chatmemory

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const (
	overScope = "pfmchat-7-70.scope" // of a chat that ended
	livesJobs = manager + "/" + slice + "/" + chatA + "/jobs"
	overJobs  = manager + "/" + slice + "/" + overScope + "/jobs"
	gone      = "/gone (deleted)"
	kept      = "/srv/web"
)

// scratch is a folder in a temporary directory.
func scratch() string { return paths.SystemTempDir() + "/x" }

// leftHost is a host with the living chat a, and an ended chat's scope with left in it: orphans in that scope's
// jobs unless they say other.
func leftHost(t *testing.T, limitGB int, left ...running) *fakeHost {
	t.Helper()
	host := newHost(t, 1, herdrChat(100, "a")...)
	host.mustPass() // a's scope and its parts are made
	host.limited(overScope, "max", "max")
	host.limited(overScope+"/chat", "max", "max")
	host.limited(overScope+"/jobs", "max", "max")
	for index := range left {
		host.leave(left[index])
	}
	host.keeper = host.newKeeper(limitGB)
	host.log.Reset()
	host.alarm.Reset()
	return host
}

func (host *fakeHost) leave(one running) {
	if one.parent == 0 {
		one.parent = 1
	}
	if one.argv == "" {
		one.argv = "job"
	}
	if one.group == "" {
		one.group = overJobs
	}
	if one.env == nil {
		one.env = []string{ourMark()}
	}
	if one.exe == "" {
		one.exe = "/opt/" + filepath.Base(strings.Fields(one.argv)[0])
	}
	host.start(one)
}

// signals is what was sent since the last call, "pid:signal" each.
func (host *fakeHost) signals() string {
	sent := make([]string, len(host.kernel.Sent))
	for index, one := range host.kernel.Sent {
		sent[index] = fmt.Sprintf("%d:%d", one.PID, one.Sig)
	}
	host.kernel.Sent = nil
	return strings.Join(sent, " ")
}

// after moves the time on by d, makes a pass and returns what it sent.
func (host *fakeHost) after(d time.Duration) string {
	host.t.Helper()
	host.clock.Advance(d)
	host.mustPass()
	return host.signals()
}

func TestWhatNobodyOwnsIsEndedOnTime(t *testing.T) {
	const minutes, day = 10 * time.Minute, 24 * time.Hour
	for _, test := range []struct {
		name  string
		after time.Duration
		left  []running
		want  string
	}{
		{"a living chat's job in a deleted folder", minutes, []running{
			{pid: 200, group: livesJobs, cwd: gone},
		}, "200:15"},
		{"an ended chat's job in a deleted folder", minutes, []running{{pid: 200, cwd: gone}}, "200:15"},
		{"one the service manager took in", minutes, []running{
			{pid: 190, argv: "systemd --user", group: session, cwd: "/"}, {pid: 200, parent: 190, cwd: gone},
		}, "200:15"},
		{"a tree, parents first", minutes, []running{
			{pid: 202, start: 100, cwd: gone},
			{pid: 201, start: 150, parent: 202, cwd: gone},
			{pid: 200, parent: 201, cwd: gone},
		}, "202:15 201:15 200:15"},
		{"an ended chat's job in a temporary folder", day, []running{{pid: 200, cwd: scratch()}}, "200:15"},
		{"one in the temporary directory itself", day, []running{{pid: 200, cwd: paths.SystemTempDir()}}, "200:15"},
		{"a tree in temporary folders, one deleted", day, []running{
			{pid: 200, cwd: scratch()}, {pid: 201, parent: 200, cwd: scratch() + " (deleted)"},
		}, "200:15 201:15"},
	} {
		for _, limit := range []int{1, 0} {
			t.Run(fmt.Sprintf("%s, limit %d", test.name, limit), func(t *testing.T) {
				host := leftHost(t, limit, test.left...)
				if first, early := host.after(0), host.after(test.after-time.Second); first+early != "" {
					t.Fatalf("sent %q and %q before its time", first, early)
				}
				if got := host.after(time.Second); got != test.want {
					t.Fatalf("sent %q, want %q", got, test.want)
				}
			})
		}
	}
}

// Beside each stands an orphan that is ended, at a time when both rules are due.
func TestWhatMayBeNeededIsNeverEnded(t *testing.T) {
	for _, test := range []struct {
		name string
		left []running
	}{
		{"an ended chat's job in a folder that is there", []running{{pid: 200, cwd: kept}}},
		{"a folder beside the temporary directory", []running{{pid: 200, cwd: paths.SystemTempDir() + "x/y"}}},
		{"a living chat's job in a temporary folder", []running{{pid: 200, group: livesJobs, cwd: scratch()}}},
		{"a living chat's job in an ended one's scope", []running{
			{pid: 200, cwd: scratch(), env: []string{ourMark(), "CROSSCHAT_CHAT=a"}},
		}},
		{"a job of the engine", []running{{pid: 200, parent: 101, group: livesJobs, cwd: gone}}},
		{"a job of the chat's shell", []running{{pid: 200, parent: 102, group: livesJobs, cwd: gone}}},
		{"a job of another job that is kept", []running{{pid: 200, cwd: kept}, {pid: 201, parent: 200, cwd: gone}}},
		{"an engine", []running{{pid: 200, argv: "claude --resume z", cwd: gone}}},
		{"an engine below", []running{{pid: 200, cwd: gone}, {pid: 201, parent: 200, argv: "codex", cwd: gone}}},
		{"another install's chat host below", []running{
			{pid: 200, cwd: gone},
			{pid: 201, parent: 200, argv: "/opt/pfm internal seat-host z", env: []string{"X=1"}, cwd: gone},
		}},
		{"a tmux server", []running{{pid: 200, argv: "tmux -L work new", name: "tmux: server", cwd: gone}}},
		{"a tmux server below", []running{
			{pid: 200, cwd: gone}, {pid: 201, parent: 200, argv: "tmux new", name: "tmux: server", cwd: gone},
		}},
		{"a Herdr server below", []running{
			{pid: 200, cwd: gone}, {pid: 201, parent: 200, argv: "herdr server", cwd: gone},
		}},
		{"pfm's own program", []running{{pid: 200, exe: ownPfm(), cwd: gone}}},
		{"crosschat's own program below", []running{
			{pid: 200, cwd: gone}, {pid: 201, parent: 200, exe: ownCrosschat(), cwd: gone},
		}},
		{"one outside every scope", []running{{pid: 200, group: session, cwd: gone}}},
		{"one with another below in the chat's own part of the scope", []running{
			{pid: 200, cwd: gone},
			{pid: 201, parent: 200, group: manager + "/" + slice + "/" + overScope + "/chat", cwd: gone},
		}},
		{"one below that left the scope", []running{
			{pid: 200, cwd: gone}, {pid: 201, parent: 200, group: session, cwd: gone},
		}},
		{"another user's", []running{{pid: 200, uid: 2000, cwd: gone}}},
		{"one with another user's below", []running{
			{pid: 200, cwd: gone}, {pid: 201, parent: 200, uid: 2000, cwd: gone},
		}},
		{"a tree with one in a folder that is there", []running{
			{pid: 200, cwd: gone}, {pid: 201, parent: 200, cwd: kept},
		}},
		{"a tree in temporary folders but for one", []running{
			{pid: 200, cwd: scratch()}, {pid: 201, parent: 200, cwd: kept}, {pid: 202, parent: 201, cwd: scratch()},
		}},
		{"a tree with a deleted and a temporary folder", []running{
			{pid: 200, cwd: gone}, {pid: 201, parent: 200, cwd: scratch()},
		}},
		{"one whose folder is withheld", []running{{pid: 200}}},
		{"a job of a chat right under Herdr", []running{
			{pid: 150, argv: "herdr server", group: session},
			{pid: 151, parent: 150, argv: "claude", group: session, env: []string{"HOME=" + seatHome, "CROSSCHAT_CHAT=p"}},
			{pid: 200, cwd: scratch(), env: []string{"HOME=" + seatHome, "CROSSCHAT_CHAT=p"}},
		}},
	} {
		// With no limit nothing is moved: what a limit takes out of an ended chat's jobs is still in them.
		for _, limit := range []int{1, 0} {
			t.Run(fmt.Sprintf("%s, limit %d", test.name, limit), func(t *testing.T) {
				host := leftHost(t, limit, append(slices.Clone(test.left), running{pid: 900, cwd: gone})...)
				host.mustPass()
				if got := host.after(25 * time.Hour); got != "900:15" {
					t.Fatalf("sent %q, want %q", got, "900:15")
				}
				if got := host.after(10 * time.Second); got != "900:9" {
					t.Fatalf("sent %q after the grace, want %q", got, "900:9")
				}
			})
		}
	}
	t.Run("one whose program is withheld", func(t *testing.T) {
		host := leftHost(t, 1, running{pid: 200, cwd: gone}, running{pid: 900, cwd: gone})
		removeAll(t, host.path("proc/200/exe"))
		host.mustPass()
		if got := host.after(10 * time.Minute); got != "900:15" {
			t.Fatalf("sent %q, want %q", got, "900:15")
		}
	})
	t.Run("one of a chat that is not the one named", func(t *testing.T) {
		host := leftHost(t, 1, running{pid: 200, cwd: gone}, running{pid: 900, group: livesJobs, cwd: gone})
		host.keeper.Only = 100
		host.mustPass()
		if got := host.after(10 * time.Minute); got != "900:15" {
			t.Fatalf("sent %q, want %q", got, "900:15")
		}
	})
}

// A folder that could not be read is not a deleted one: it is told, and the 10 minutes start again.
func TestAFolderThatCannotBeReadIsUnknown(t *testing.T) {
	host := leftHost(t, 1, running{pid: 200, cwd: gone}, running{pid: 900, cwd: gone})
	host.mustPass()
	removeAll(t, host.path("proc/200/cwd"))
	host.write("proc/200/cwd", "")
	host.clock.Advance(10 * time.Minute)
	_, err := host.pass()
	want := "read the working folder of pid 200: readlink " + host.path("proc/200/cwd") + ": invalid argument"
	if err == nil || err.Error() != want {
		t.Fatalf("Pass = %v, want %q", err, want)
	}
	if got := host.signals(); got != "900:15" {
		t.Fatalf("sent %q, want %q", got, "900:15")
	}
	host.end(900)
	host.link("proc/200/cwd", gone)
	for _, step := range []struct {
		after time.Duration
		want  string
	}{{sweepInterval, ""}, {10*time.Minute - time.Second, ""}, {time.Second, "200:15"}} {
		if got := host.after(step.after); got != step.want {
			t.Fatalf("%s later: sent %q, want %q", step.after, got, step.want)
		}
	}
}

func TestARestartKeepsTheCountsAndAClockSetBackDropsThem(t *testing.T) {
	for _, limit := range []int{1, 0} {
		host := leftHost(t, limit, running{pid: 200, cwd: gone}, running{pid: 201, cwd: scratch()})
		restarted := func() {
			t.Helper()
			host.keeper.keep()
			host.keeper = host.newKeeper(limit)
			host.keeper.State = host.path("state.json")
			host.keeper.start()
			if err := host.keeper.load(); err != nil {
				t.Fatal(err)
			}
		}
		host.keeper.State = host.path("state.json")
		host.mustPass()
		host.clock.Advance(10*time.Minute - time.Second)
		restarted()
		if early, due := host.after(0), host.after(time.Second); early != "" || due != "200:15" {
			t.Fatalf("limit %d: sent %q, then %q, want the count kept", limit, early, due)
		}
		host.end(200)
		host.clock.Advance(24*time.Hour - 10*time.Minute - time.Second)
		restarted()
		if early, due := host.after(0), host.after(time.Second); early != "" || due != "201:15" {
			t.Fatalf("limit %d: sent %q, then %q, want the ended chat's count kept", limit, early, due)
		}
		host.end(201)
		host.leave(running{pid: 202, cwd: gone})
		host.mustPass()
		host.clock.Fake = clock.NewFake(host.clock.Now().Add(-time.Hour))
		if first, due := host.after(0), host.after(10*time.Minute); first != "" || due != "202:15" {
			t.Fatalf("limit %d: with the clock set back sent %q, then %q", limit, first, due)
		}
	}
}
