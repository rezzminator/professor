package gather

import (
	"context"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// TestHerdrTerminalListedNeverReadsABadListingAsAbsent: a terminal is listed
// or not only on a well-formed pane.list; a malformed or duplicate listing is
// an error, never "not listed".
func TestHerdrTerminalListedNeverReadsABadListingAsAbsent(t *testing.T) {
	t.Parallel()
	pane := paneJSON("w1:p1", "term-1", "")
	for _, tc := range []struct {
		name, list string
		want       bool
		wantErr    string
	}{
		{"listed", listAnswer(pane), true, ""},
		{"absent", listAnswer(), false, ""},
		{"duplicate", listAnswer(pane, pane), false, "duplicate"},
		{"envelope", `{"result":{"type":"pane_info"}}`, false, "want pane_list"},
		{"refused", `{"error":{"code":"internal","message":"down"}}`, false, "list Herdr panes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := HerdrTerminalListed(context.Background(), herdrSplit(t, tc.list, "").socket, "term-1")
			if got != tc.want {
				t.Fatalf("HerdrTerminalListed() = %v %v, want %v", got, err, tc.want)
			}
			if tc.wantErr == "" && err != nil ||
				tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("HerdrTerminalListed() error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

// TestHerdrSeatBlockedReadsItsOwnPaneOfTheListing: a seat is blocked exactly
// when the pane.list its probe read shows its own pane's agent blocked; a
// working neighbour, a pane the listing lacks and a refused listing are not.
// Its agent status is its own pane's, "" where the listing has none to read.
func TestHerdrSeatBlockedReadsItsOwnPaneOfTheListing(t *testing.T) {
	t.Parallel()
	listed := herdrSplit(t, listAnswer(
		`{"pane_id":"w1:p1","workspace_id":"w1","terminal_id":"term-1","agent_status":"blocked"}`,
		`{"pane_id":"w1:p2","workspace_id":"w1","terminal_id":"term-2","agent_status":"working"}`,
	), "").socket
	refused := herdrSplit(t, `{"error":{"code":"internal","message":"down"}}`, "").socket
	rows := probeHerdrSeatRows(context.Background(), []fleetdb.Seat{
		herdrSeat("a", listed, "w1:p1"), herdrSeat("b", listed, "w1:p2"),
		herdrSeat("c", listed, "w1:p9"), herdrSeat("d", refused, "w1:p1"),
	})
	want := []struct {
		blocked bool
		status  string
	}{{true, "blocked"}, {false, "working"}, {false, ""}, {false, ""}}
	if len(rows) != len(want) {
		t.Fatalf("probeHerdrSeatRows() = %d rows, want %d", len(rows), len(want))
	}
	for index, row := range rows {
		if row.Blocked() != want[index].blocked || row.AgentStatus() != want[index].status {
			t.Errorf("seat on %s pane %s (probe err %v): Blocked()=%v AgentStatus()=%q, want %+v",
				row.Seat.HerdrSocket, row.Seat.HerdrPane, row.Err, row.Blocked(), row.AgentStatus(), want[index])
		}
	}
}
