package gather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

type herdrServer struct {
	socket string
	mu     sync.Mutex
	calls  map[string]int
}

func (s *herdrServer) count(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[method]
}

func (s *herdrServer) total() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, count := range s.calls {
		total += count
	}
	return total
}

// serveHerdr hands each request on a fresh socket to answer, which calls send
// now or later; send puts the request's id into reply and closes. A reply that
// is no JSON object goes out as it is, "" hangs up.
func serveHerdr(t *testing.T, answer func(method, pane string, send func(reply string))) *herdrServer {
	t.Helper()
	server := &herdrServer{socket: filepath.Join(testjail.ShortRoot(t), "herdr.sock"), calls: map[string]int{}}
	listener, err := net.Listen("unix", server.socket)
	must(t, err)
	done := make(chan struct{})
	go func() {
		defer close(done)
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
			server.mu.Lock()
			server.calls[req.Method]++
			server.mu.Unlock()
			answer(req.Method, req.Params.Pane, func(reply string) {
				var envelope map[string]any
				if json.Unmarshal([]byte(reply), &envelope) == nil {
					envelope["id"] = req.ID
					_ = json.NewEncoder(conn).Encode(envelope)
				} else if reply != "" {
					_, _ = fmt.Fprintln(conn, reply)
				}
				_ = conn.Close()
			})
		}
	}()
	t.Cleanup(func() {
		must(t, listener.Close())
		<-done
	})
	return server
}

// fakeHerdr answers each request at once with reply's text.
func fakeHerdr(t *testing.T, reply func(method, pane string) string) *herdrServer {
	t.Helper()
	return serveHerdr(t, func(method, pane string, send func(string)) { send(reply(method, pane)) })
}

// herdrSplit answers pane.list with list and pane.get and pane.process_info with other.
func herdrSplit(t *testing.T, list, other string) *herdrServer {
	t.Helper()
	return fakeHerdr(t, func(method, _ string) string {
		switch method {
		case "pane.list":
			return list
		case "pane.get", "pane.process_info":
			return other
		}
		return `{"error":{"code":"unexpected_method","message":"` + method + `"}}`
	})
}

// herdrOwner answers pane.list with list and every other request with pane's
// processes under shell, running before first.
func herdrOwner(t *testing.T, list, pane string, shell int, before ...func()) *herdrServer {
	t.Helper()
	return fakeHerdr(t, func(method, _ string) string {
		if method == "pane.list" {
			return list
		}
		for _, hook := range before {
			hook()
		}
		return processInfo(pane, shell)
	})
}

func processInfo(pane string, shell int) string {
	return fmt.Sprintf(
		`{"result":{"type":"pane_process_info","process_info":{"pane_id":%q,"shell_pid":%d}}}`,
		pane, shell,
	)
}

// paneList is a pane.list answer's result; listAnswer the whole answer.
func paneList(panes ...string) string {
	return `{"type":"pane_list","panes":[` + strings.Join(panes, ",") + `]}`
}

func listAnswer(panes ...string) string { return `{"result":` + paneList(panes...) + `}` }

// paneJSON is one listed pane; its workspace is the pane id's first half.
func paneJSON(pane, terminal, cwd string) string {
	workspace, _, _ := strings.Cut(pane, ":")
	text := fmt.Sprintf(`{"pane_id":%q,"workspace_id":%q,"terminal_id":%q`, pane, workspace, terminal)
	if cwd != "" {
		text += fmt.Sprintf(`,"cwd":%q`, cwd)
	}
	return text + "}"
}

// herdrListingFixture is a pane.list result as a listing decodes it.
func herdrListingFixture(t *testing.T, body string) *herdrListing {
	t.Helper()
	panes, err := herdr.ParsePanes(json.RawMessage(body))
	must(t, err)
	return &herdrListing{panes: panes, unproven: provenHerdrPanes(panes)}
}

func herdrSeat(id, socket, pane string) fleetdb.Seat {
	return fleetdb.Seat{SeatID: id, Backend: "herdr", State: "live", HerdrSocket: socket, HerdrPane: pane}
}

// chatSeat is a cc chat's live seat as its birth leaves it; host 0 is a seat
// never stamped with a supervisor.
func chatSeat(id, socket, pane, terminal string, host int) fleetdb.Seat {
	seat := herdrSeat(id, socket, pane)
	seat.SessionID, seat.Engine, seat.HerdrTerminalID = id, "cc", terminal
	seat.HerdrWorkspace, _, _ = strings.Cut(pane, ":")
	if host != 0 {
		seat.SeatHostPID, seat.SeatHostStart = host, 9
	}
	return seat
}

// supervisor is seat id's seat-host process, born at 9.
func supervisor(id string, parent int) fakeProcess {
	return fakeProcess{
		cmdline: []string{"pfm", "internal", "seat-host", id},
		stat:    ProcStat{ParentPID: parent, StartTime: 9},
	}
}

// hostProcs is the pane shell 10 and each named seat's supervisor under it.
func hostProcs(hosts map[int]string) *fakeProcFS {
	procs := &fakeProcFS{processes: map[int]fakeProcess{
		10: {cmdline: []string{"zsh"}, stat: ProcStat{ParentPID: 1, StartTime: 3}},
	}}
	for pid, id := range hosts {
		procs.processes[pid] = supervisor(id, 10)
	}
	return procs
}

func must(t *testing.T, errs ...error) {
	t.Helper()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
}

func closing(t *testing.T, db *fleetdb.Store) *fleetdb.Store {
	t.Helper()
	t.Cleanup(func() { must(t, db.Close()) })
	return db
}

// openState is a shared state file holding seats.
func openState(t *testing.T, seats ...fleetdb.Seat) (*fleetdb.Store, paths.Values) {
	t.Helper()
	values := paths.Values{StateDB: filepath.Join(t.TempDir(), "pfm.db")}
	db := closing(t, fleetdb.OpenSharedState(context.Background(), values))
	putSeats(t, db, seats...)
	return db, values
}

func readOnlyState(t *testing.T, values paths.Values) *fleetdb.Store {
	t.Helper()
	return closing(t, fleetdb.OpenSharedStateReadOnly(context.Background(), values))
}

func putSeats(t *testing.T, db *fleetdb.Store, seats ...fleetdb.Seat) {
	t.Helper()
	for index := range seats {
		must(t, db.PutSeat(context.Background(), seats[index]))
	}
}

func storedSeat(t *testing.T, db *fleetdb.Store, id string) fleetdb.Seat {
	t.Helper()
	seat, found, err := db.Seat(context.Background(), id)
	if err != nil || !found {
		t.Fatalf("read back seat %s: found=%t err=%v", id, found, err)
	}
	return seat
}

// listSeats is the listing as a scan runs it: probe, then prove.
func listSeats(db *fleetdb.Store, proc ProcFS, readOnly bool, seats ...fleetdb.Seat) []HerdrSeat {
	ctx := context.Background()
	return proveHerdrSeats(ctx, db, proc, probeHerdrSeatRows(ctx, seats), readOnly)
}
