package gather

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// Seats whose own seat-host is their saved supervisor are proved side by side,
// in listing order whichever answers first. A legacy launcher's seat is proved
// after what the seats before it retired: the seat that held its pane, its
// supervisor dead, is lost by then and no second claim on the launcher. A hosted
// seat that moved onto the recorded pane of a dead seat listed before it takes
// that pane over in the same listing.
func TestProvedListingProvesHostedSeatsSideBySide(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := closing(t, fleetdb.OpenSharedStateMemory(ctx))
	const hosted = 3
	proc := hostProcs(nil)
	proc.processes[30] = fakeProcess{
		cmdline: []string{"pfm", "internal", "launch", "--engine", "cc"},
		stat:    ProcStat{ParentPID: 10, StartTime: 9},
	}
	panes := []string{paneJSON("w9:p1", "t9", "/jail/w9")}
	for index := range hosted {
		proc.processes[20+index] = supervisor(fmt.Sprintf("hosted-%d", index), 10)
		workspace := fmt.Sprintf("w%d", index)
		panes = append(panes, paneJSON(workspace+":p1", fmt.Sprintf("t%d", index), "/jail/"+workspace))
	}
	// No hosted seat's shell is answered before every one was asked for, and
	// they are answered last asked first.
	arrived := make(chan func(), hosted)
	go func() {
		held := []func(){}
		for range hosted {
			held = append(held, <-arrived)
		}
		for index := range held {
			held[hosted-1-index]()
		}
		for answer := range arrived {
			answer()
		}
	}()
	server := serveHerdr(t, func(method, pane string, send func(string)) {
		if method == "pane.list" {
			send(listAnswer(panes...))
			return
		}
		arrived <- func() { send(processInfo(pane, 10)) }
	})
	stamped := func(id, pane, terminal string, pid int) fleetdb.Seat {
		seat := chatSeat(id, server.socket, pane, terminal, pid)
		seat.SessionID, seat.Engine = "", ""
		return seat
	}
	lost := stamped("lost", "w9:p7", "", 0)
	lost.State, lost.HerdrWorkspace = "lost", ""
	seats := []fleetdb.Seat{
		stamped("exited", "w9:p0", "t9", 99),
		stamped("launched", "w9:p1", "", 0),
		stamped("vacated", "w0:p1", "t-vacated", 98),
		lost,
	}
	for index := range hosted {
		// hosted-0 is recorded on the pane it left; its terminal is on w0:p1 now.
		pane := map[bool]string{true: "w0:p9", false: fmt.Sprintf("w%d:p1", index)}[index == 0]
		seats = append(seats, stamped(fmt.Sprintf("hosted-%d", index), pane, fmt.Sprintf("t%d", index), 20+index))
	}
	putSeats(t, db, seats...)
	got := []string{}
	for _, row := range listSeats(db, proc, false, seats...) {
		got = append(got, fmt.Sprintf("%s %s %v", row.Seat.SeatID, row.CWD, row.Err))
	}
	want := []string{
		"exited  HERDR DEAD exited: saved supervisor exited", "launched /jail/w9 <nil>",
		"vacated  HERDR DEAD vacated: saved supervisor exited",
		"hosted-0 /jail/w0 <nil>", "hosted-1 /jail/w1 <nil>", "hosted-2 /jail/w2 <nil>",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("listing = %q, want %q", got, want)
	}
	if count := server.count("pane.list"); count != 1 {
		t.Errorf("pane.list asked %d times, want one listing for the one socket", count)
	}
	if exited := storedSeat(t, db, "exited"); exited.State != "lost" {
		t.Errorf("seat exited = state %q, want it retired as lost", exited.State)
	}
}
