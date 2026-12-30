package fleet

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// An omp typed into a Herdr pane is a live row of the chat Herdr says it shows, in the place of that chat's dead
// seat, once its omp runs; a live seat's own pane adds none, and a session file pfm does not know is said.
func TestHandStartedOMPIsALiveRow(t *testing.T) {
	const chat = "019f0000-0000-7000-8000-00000000000a"
	testjail.Fleet(t)
	root := t.TempDir()
	values := paths.Values{Roots: map[pfmengine.ID][]string{pfmengine.OMP: {root}}}
	file := func(root string) string {
		return filepath.Join(root, "sessions", "-x", "2030-01-02T03-04-05-006Z_"+chat+".jsonl")
	}
	for _, tc := range []struct {
		name, file, runs string
		seats            []fleetdb.Seat
		live             bool
		fails            bool
	}{
		{name: "typed", file: file(root), runs: "omp", live: true},
		{
			name: "of a dead seat", file: file(root), runs: "omp", live: true,
			seats: []fleetdb.Seat{{SeatID: "old", State: "lost", SessionID: chat}},
		},
		{name: "restored, not started yet", file: file(root), runs: "zsh"},
		{name: "a file pfm does not know", file: file("/elsewhere"), runs: "omp", fails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket := filepath.Join(testjail.ShortRoot(t), "h.sock")
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = listener.Close() })
			go func() {
				for {
					conn, err := listener.Accept()
					if err != nil {
						return
					}
					var request struct{ ID, Method string }
					_ = json.NewDecoder(conn).Decode(&request)
					result := map[string]any{"type": "pane_list", "panes": []any{
						map[string]any{
							"pane_id":      "w1:p1",
							"workspace_id": "w1",
							"terminal_id":  "term",
							"agent":        "omp",
							"cwd":          "/work",
							"agent_session": map[string]any{
								"source": "herdr:omp",
								"agent":  "omp",
								"kind":   "path",
								"value":  tc.file,
							},
						},
					}}
					if request.Method == "pane.process_info" {
						result = map[string]any{"type": "pane_process_info", "process_info": map[string]any{
							"pane_id": "w1:p1", "shell_pid": 41,
							"foreground_processes": []any{map[string]any{"pid": 42, "name": tc.runs, "argv0": tc.runs}},
						}}
					}
					_ = json.NewEncoder(conn).Encode(map[string]any{"id": request.ID, "result": result})
					_ = conn.Close()
				}
			}()
			t.Setenv("HERDR_SOCKET_PATH", socket)
			var seats []gather.HerdrSeat
			for _, seat := range tc.seats {
				seats = append(seats, gather.HerdrSeat{Seat: seat})
			}
			want := fleetdb.Seat{
				Backend: "herdr", Engine: "om", State: "live", SessionID: chat,
				HerdrSocket: socket, HerdrPane: "w1:p1", HerdrWorkspace: "w1",
			}
			got, err := withOMPWindows(context.Background(), values, seats)
			if (err != nil) != tc.fails || (len(got) == 1) != tc.live ||
				tc.live && (got[0].Seat != want || got[0].CWD != "/work") {
				t.Fatalf("rows %+v, %v; want live %t, an error %t", got, err, tc.live, tc.fails)
			}
			owned := gather.HerdrSeat{Seat: want}
			owned.Seat.SeatID = "owner"
			if got, err = withOMPWindows(
				context.Background(),
				values,
				[]gather.HerdrSeat{owned},
			); len(got) != 1 ||
				err != nil {
				t.Errorf("beside the pane's own seat: %+v, %v; want that seat alone", got, err)
			}
		})
	}
}
