package chatmemory

import (
	"context"
	"testing"
	"time"
)

// The escape of 2026-12-29: a chat whose engine Herdr started itself, with no seat-host and no install mark, in a
// scope the host's spill service made, ran without a limit.
func TestAnEngineRightUnderHerdrIsHeldWithItsJobs(t *testing.T) {
	spilled := func(pid string) string { return "/user.slice/user-1000.slice/interactive-spill-" + pid + ".scope" }
	names := []string{"HOME=" + seatHome, "CROSSCHAT_CHAT=a"}
	host := newHost(t, 24,
		running{pid: 50, parent: 1, argv: "herdr server", group: spilled("50")},
		running{pid: 100, parent: 50, argv: "claude --session-id 1", env: names, group: spilled("100")},
		running{pid: 101, parent: 100, argv: "bash -c make", env: names, group: spilled("101")},
		running{pid: 102, parent: 101, argv: "worker", env: names, group: spilled("102")},
		running{pid: 103, parent: 1, argv: "orphan", env: names, group: spilled("103")},
		running{pid: 60, parent: 50, argv: "zsh", env: names, group: spilled("60")},
	)
	host.mustPass()
	for pid, want := range map[int]string{
		50: "interactive-spill-50.scope", 60: "interactive-spill-60.scope", 100: chatA + "/chat",
		101: chatA + "/jobs", 102: chatA + "/jobs", 103: chatA + "/jobs",
	} {
		if got := host.unit(pid); got != want {
			t.Errorf("pid %d is in %s, want %s", pid, got, want)
		}
	}
	const held = "28991029248 0, 25769803776 0"
	if got := host.limits(chatA) + ", " + host.limits(chatA+"/jobs"); got != held {
		t.Fatalf("limits %s, want %s", got, held)
	}
	host.clock.Advance(youngAge)
	host.mustPass()
	// Between two full reads no job of it is read.
	const job = "proc/102/stat"
	stat := host.read(job)
	host.tear(102)
	if got := host.named(time.Second); got != nil {
		t.Fatalf("an idle pass read %v", got)
	}
	host.write(job, stat+"\n")
	// What the chat left is this install's after a restart of the service too.
	host.end(100, 101)
	host.keeper = host.newKeeper(2)
	host.mustPass()
	if got := host.limits(chatA + "/jobs"); got != "2147483648 0" {
		t.Fatalf("after a restart its jobs have the limits %s", got)
	}
	if err := Lift(context.Background(), host.runner, host.groups, testUID, seatHome); err != nil {
		t.Fatal(err)
	}
	if got := host.limits(chatA); got != "max max" {
		t.Fatalf("after Lift the limits are %s", got)
	}
}
