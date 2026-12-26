//go:build jail

package gather

import (
	"context"
	"os/exec"
	"testing"
)

func TestProveHerdrSeatSupervisorIdentity(t *testing.T) {
	t.Parallel()
	const none, failed, lost, live = "", "failed", "lost", "live"
	for _, test := range []struct {
		name        string
		terminal    string
		host        bool
		stamp       uint64 // of the running supervisor; 0: born at 9, seat never stamped
		owned, dead bool
		launch      bool   // the process at pid 20 is a legacy launch, not a seat-host
		other       string // state of a second seat on the same terminal, "" for none
	}{
		{"starting", "terminal-one", true, 9, true, false, false, none},
		{"retrying-empty-foreground", "terminal-one", true, 9, true, false, false, none},
		{"moved", "terminal-one", true, 9, true, false, false, none},
		{"recycled-terminal", "terminal-other", true, 9, false, false, false, none},
		{"dead", "terminal-one", false, 9, false, true, false, none},
		{"reused-pid", "terminal-one", true, 10, false, true, false, none},
		{"recycled-during-proof", "terminal-one", true, 9, false, false, false, none},
		// The chat exits during the proof: its supervisor is gone by the time its
		// still-listed pane answers with no shell, which proves the seat dead.
		{"shell-gone-supervisor-exited", "terminal-one", true, 9, false, true, false, none},
		// The kernel's own reader (sysctl on macOS, /proc on Linux) proves an
		// exited supervisor dead before its recycled pane is asked (forecast C30).
		{"dead-native-reader", "terminal-recycled", false, 9, false, true, false, none},
		{"legacy-exact-host", "", true, 0, true, false, false, none},
		{"legacy-launch", "", true, 0, true, false, true, none},
		{"ambiguous-legacy-launch", "", true, 0, false, false, true, live},
		{"historical-lost-launch", "", true, 0, true, false, true, lost},
		{"historical-failed-launch", "", true, 0, true, false, true, failed},
		{"failed-live-host-launch", "", true, 0, false, false, true, failed},
		{"legacy-engine-only", "", false, 0, false, false, false, none},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			canonical, shell := "w1:p1", 10
			if test.name == "moved" {
				canonical = "w8:p4"
			}
			if test.name == "shell-gone-supervisor-exited" {
				shell = 0
			}
			list := listAnswer(paneJSON(canonical, "terminal-one", ""))
			seat := chatSeat("owner", herdrOwner(t, list, canonical, shell).socket, "w1:p1", test.terminal, 0)
			if test.stamp > 0 {
				seat.SeatHostPID, seat.SeatHostStart = 20, 9
			}
			if test.name == "dead-native-reader" {
				exited := exec.Command("true")
				must(t, exited.Run())
				seat.SeatHostPID = exited.ProcessState.Pid()
			}
			proc := hostProcs(nil)
			if test.host {
				host := supervisor("owner", 10)
				if test.stamp != 0 {
					host.stat.StartTime = test.stamp
				}
				if test.launch {
					host.cmdline = []string{"/jail/pfm", "internal", "launch", "--engine", "cc"}
				}
				proc.processes[20] = host
			}
			db, _ := openState(t, seat)
			if test.other != none {
				other := seat
				other.SeatID, other.State, other.HerdrPane = "other", test.other, "w1:p9"
				other.HerdrTerminalID = "terminal-one"
				switch test.name {
				case "historical-lost-launch", "historical-failed-launch":
					other.HerdrPane = seat.HerdrPane
				case "failed-live-host-launch":
					other.SeatHostPID, other.SeatHostStart = 20, 9
				}
				putSeats(t, db, other)
			}
			var reader ProcFS = proc
			switch test.name {
			case "recycled-during-proof":
				reader = &recyclingHerdrProofProc{ProcFS: proc}
			case "shell-gone-supervisor-exited":
				reader = &exitingHerdrProofProc{ProcFS: proc}
			case "dead-native-reader":
				reader = nativeProcFS()
			}
			got, owned, err := ProveHerdrSeat(context.Background(), db, reader, seat)
			if owned != test.owned || (err == nil) != (test.owned || test.dead) {
				t.Fatalf("proof owned=%v err=%v; want owned=%v dead=%v", owned, err, test.owned, test.dead)
			}
			if owned && (got.HerdrPane != canonical || got.HerdrTerminalID != "terminal-one" ||
				got.SeatHostPID != 20 || got.SeatHostStart != 9) {
				t.Fatalf("canonical proof=%+v", got)
			}
			if stored := storedSeat(t, db, seat.SeatID); owned && stored.HerdrPane != canonical {
				t.Fatalf("move not persisted: %+v", stored)
			}
		})
	}
}
