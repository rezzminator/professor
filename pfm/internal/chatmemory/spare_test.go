package chatmemory

import (
	"os"
	"strings"
	"testing"
)

// The kernel takes a chat's jobs before its engine: each is marked once, and a mark of its own is kept.
func TestJobsAreKilledBeforeTheEngine(t *testing.T) {
	chat := herdrChat(100, "a")
	chat[1].score = 500 // born under another chat's job
	host := newHost(t, 24, append(chat,
		running{pid: 104, parent: 102, argv: "chrome", score: 300},
		running{pid: 105, parent: 102, argv: "shielded", score: -500},
		running{pid: 106, parent: 102, argv: "gone-first", score: 1000},
		running{pid: 107, parent: 102, argv: "aside", group: manager + "/run-1.service"},
		running{pid: 108, parent: 101, argv: "pfm mcp serve", exe: ownPfm()},
		running{pid: 109, parent: 102, argv: "crosschat watch", exe: ownCrosschat(), score: 500},
		running{pid: 110, parent: 109, argv: "sh", score: 250},
		running{pid: 111, parent: 102, argv: "pfm test", exe: "/work/bin/pfm"},
	)...)
	scores := func() string {
		var all []string
		for pid := 100; pid < 112; pid++ {
			all = append(all, host.score(pid))
		}
		return strings.Join(all, " ")
	}
	host.mustPass()
	if got, want := scores(), "0 0 500 500 300 -500 1000 0 250 250 500 500"; got != want {
		t.Fatalf("scores = %s, want %s", got, want)
	}
	host.write("proc/103/oom_score_adj", "0\n") // it set its own since
	host.mustPass()
	if got, want := scores(), "0 0 500 0 300 -500 1000 0 250 250 500 500"; got != want {
		t.Fatalf("scores after a second pass = %s, want %s", got, want)
	}
	// The same process goes on as another program.
	if err := os.Symlink(ownPfm(), host.path("proc/110/exe")); err != nil {
		t.Fatal(err)
	}
	host.mustPass()
	if got := host.score(110) + " " + host.unit(110); got != "250 "+chatA+"/chat" {
		t.Fatalf("a shell that became pfm = %s, want 250 beside the engine", got)
	}
	host.end(103)
	host.mustPass()
	host.start(running{pid: 103, parent: 102, start: 5000, argv: "later", group: host.group(102)})
	host.mustPass()
	if got := host.score(103); got != "500" {
		t.Fatalf("a new process on an old pid scores %s, want 500", got)
	}

	// Under a service that starts its programs at 200, a job inherits that.
	served := herdrChat(100, "a")
	for index := range served {
		served[index].score = 200
	}
	host = newHost(t, 24, served...)
	host.mustPass()
	if got := host.score(100) + " " + host.score(103); got != "200 500" {
		t.Fatalf("scores under a service = %s, want 200 500", got)
	}
}

// A score of the host that could not be read is read again, never taken for 0.
func TestAHostScoreThatCouldNotBeReadIsReadAgain(t *testing.T) {
	served := herdrChat(100, "a")
	for index := range served {
		served[index].score = 200
	}
	host := newHost(t, 24, served...)
	removeAll(t, host.path("proc/100/oom_score_adj"))
	host.write("proc/100/oom_score_adj/unreadable", "")
	if _, err := host.pass(); err == nil {
		t.Fatal("a pass that could not read the host's score reported nothing")
	}
	removeAll(t, host.path("proc/100/oom_score_adj"))
	host.write("proc/100/oom_score_adj", "200\n")
	host.mustPass()
	if got := host.score(102) + " " + host.score(103); got != "500 500" {
		t.Fatalf("job scores = %s, want 500 500", got)
	}
}
