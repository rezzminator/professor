package gather

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// Seats whose own seat-host is their saved supervisor are proved side by side,
// in listing order whichever answers first. A legacy launcher's seat is proved
// after what the seats before it retired: the seat that held its pane, its
// supervisor dead, is lost by then and no second claim on the launcher. A hosted
// seat that moved onto the recorded pane of a dead seat listed before it takes
// that pane over in the same listing.
func TestProvedListingProvesHostedSeatsSideBySide(t *testing.T) {
	ctx := context.Background()
	db := fleetdb.OpenSharedStateMemory(ctx)
	t.Cleanup(func() { _ = db.Close() })
	socket := filepath.Join(testjail.ShortRoot(t), "herdr.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	const hosted = 3
	proc := &fakeProcFS{processes: map[int]fakeProcess{
		10: {stat: ProcStat{ParentPID: 1, StartTime: 3}},
		30: {
			cmdline: []string{"pfm", "internal", "launch", "--engine", "cc"},
			stat:    ProcStat{ParentPID: 10, StartTime: 9},
		},
	}}
	panes := []string{`{"pane_id":"w9:p1","workspace_id":"w9","terminal_id":"t9","cwd":"/jail/w9"}`}
	seats := []fleetdb.Seat{
		{
			SeatID: "exited", Backend: "herdr", State: "live", HerdrSocket: socket, HerdrPane: "w9:p0",
			HerdrWorkspace: "w9", HerdrTerminalID: "t9", SeatHostPID: 99, SeatHostStart: 9,
		},
		{
			SeatID:         "launched",
			Backend:        "herdr",
			State:          "live",
			HerdrSocket:    socket,
			HerdrPane:      "w9:p1",
			HerdrWorkspace: "w9",
		},
	}
	seats = append(seats,
		fleetdb.Seat{
			SeatID: "vacated", Backend: "herdr", State: "live", HerdrSocket: socket, HerdrPane: "w0:p1",
			HerdrWorkspace: "w0", HerdrTerminalID: "t-vacated", SeatHostPID: 98, SeatHostStart: 9,
		},
		fleetdb.Seat{SeatID: "lost", Backend: "herdr", State: "lost", HerdrSocket: socket, HerdrPane: "w9:p7"},
	)
	for index := range hosted {
		id := fmt.Sprintf("hosted-%d", index)
		workspace := fmt.Sprintf("w%d", index)
		proc.processes[20+index] = fakeProcess{
			cmdline: []string{"pfm", "internal", "seat-host", id}, stat: ProcStat{ParentPID: 10, StartTime: 9},
		}
		panes = append(panes, fmt.Sprintf(
			`{"pane_id":"%[1]s:p1","workspace_id":"%[1]s","terminal_id":"t%[2]d","cwd":"/jail/%[1]s"}`,
			workspace,
			index,
		))
		seats = append(seats, fleetdb.Seat{
			SeatID:      id,
			Backend:     "herdr",
			State:       "live",
			HerdrSocket: socket,
			// hosted-0 is recorded on the pane it left; its terminal is on w0:p1 now.
			HerdrPane:       map[bool]string{true: "w0:p9", false: workspace + ":p1"}[index == 0],
			HerdrWorkspace:  workspace,
			HerdrTerminalID: fmt.Sprintf("t%d", index),
			SeatHostPID:     20 + index,
			SeatHostStart:   9,
		})
	}
	for _, seat := range seats {
		if err := db.PutSeat(ctx, seat); err != nil {
			t.Fatal(err)
		}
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
	var listings atomic.Int64
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			var req struct {
				ID     string `json:"id"`
				Method string `json:"method"`
				Params struct {
					Pane string `json:"pane_id"`
				} `json:"params"`
			}
			if json.NewDecoder(conn).Decode(&req) != nil {
				_ = conn.Close()
				continue
			}
			if req.Method == "pane.list" {
				listings.Add(1)
				_, _ = fmt.Fprintf(conn, `{"id":%q,"result":{"type":"pane_list","panes":[%s]}}`+"\n",
					req.ID, strings.Join(panes, ","))
				_ = conn.Close()
				continue
			}
			arrived <- func() {
				_, _ = fmt.Fprintf(conn,
					`{"id":%q,"result":{"type":"pane_process_info","process_info":{"pane_id":%q,"shell_pid":10}}}`+"\n",
					req.ID, req.Params.Pane)
				_ = conn.Close()
			}
		}
	}()
	rows := proveHerdrSeats(ctx, db, proc, probeHerdrSeatRows(ctx, seats), false)
	got := []string{}
	for _, row := range rows {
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
	if count := listings.Load(); count != 1 {
		t.Errorf("pane.list asked %d times, want one listing for the one socket", count)
	}
	exited, found, err := db.Seat(ctx, "exited")
	if err != nil || !found || exited.State != "lost" {
		t.Errorf("seat exited = state %q, found %v, %v; want it retired as lost", exited.State, found, err)
	}
}
