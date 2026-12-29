package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

type nativeChatRequest struct {
	ID     string                     `json:"id"`
	Method string                     `json:"method"`
	Params map[string]json.RawMessage `json:"params"`
}

func nativeChatSocket(t *testing.T, handle func(nativeChatRequest) (any, string)) string {
	t.Helper()
	// Every fixture's tabs land in w6: a birth creates its place's workspace there.
	return nativeChatSocketPlaced(t, func(method, label string) (map[string]any, bool) {
		return testjail.HerdrWorkspaceReply(method, label, "w6")
	}, handle)
}

// nativeChatSocketPlaced is nativeChatSocket whose workspace requests
// workspaces answers first, given the label a request carries.
func nativeChatSocketPlaced(
	t *testing.T,
	workspaces func(method, label string) (map[string]any, bool),
	handle func(nativeChatRequest) (any, string),
) string {
	t.Helper()
	socket := filepath.Join(testjail.ShortRoot(t), "herdr.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { _ = listener.Close(); <-done })
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			func() {
				defer func() { _ = conn.Close() }()
				var req nativeChatRequest
				if err := json.NewDecoder(conn).Decode(&req); err != nil {
					// A client whose deadline passed before its write hangs up
					// unheard, as against a real Herdr; the test's own log
					// assertions judge that call.
					if errors.Is(err, io.EOF) {
						return
					}
					t.Errorf("decode native request: %v", err)
					return
				}
				var label string
				_ = json.Unmarshal(req.Params["label"], &label)
				if placed, handled := workspaces(req.Method, label); handled {
					_ = json.NewEncoder(conn).Encode(map[string]any{"id": req.ID, "ok": true, "result": placed})
					return
				}
				result, code := handle(req)
				if code != "" {
					_, _ = fmt.Fprintf(
						conn,
						`{"id":%q,"ok":false,"error":{"code":%q,"message":"fixture refusal"}}`+"\n",
						req.ID,
						code,
					)
					return
				}
				_ = json.NewEncoder(conn).Encode(map[string]any{"id": req.ID, "ok": true, "result": result})
			}()
		}
	}()
	return socket
}

func nativeChatSeat(t *testing.T, socket, state string) (config.Runtime, *fleetdb.Store, fleetdb.Seat) {
	t.Helper()
	values, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	db := fleetdb.OpenSharedState(context.Background(), values)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	seat := fleetdb.Seat{
		SeatID:         "restore-seat",
		SessionID:      "6fafd8a7-5059-4288-bf58-23e60c5fdb88",
		Engine:         string(pfmengine.Claude),
		Backend:        "herdr",
		HerdrSocket:    socket,
		HerdrPane:      "w6:p3",
		HerdrWorkspace: "w6",
		Name:           "INTEGRATION",
		State:          state,
	}
	if err := db.PutSeat(context.Background(), seat); err != nil {
		t.Fatal(err)
	}
	if err := db.WriteSeatRun(
		seat.SeatID,
		staleClaudeRun(values.Home, "--resume", seat.SessionID),
	); err != nil {
		t.Fatal(err)
	}
	return config.Runtime{Paths: values, Config: currentMachine(t, values.Home)}, db, seat
}

// nativeChatHost seeds the actual ProcFS producer shape, not an engine-name hint.
func nativeChatHost(t *testing.T, db *fleetdb.Store, seat fleetdb.Seat, alive bool, hostPIDs ...int) fleetdb.Seat {
	t.Helper()
	values, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	hostPID := 42
	if len(hostPIDs) > 0 {
		hostPID = hostPIDs[0]
	}
	seat.SeatHostPID, seat.SeatHostStart = hostPID, 100
	seat.HerdrTerminalID = "fixture-w6:p3"
	if len(hostPIDs) > 0 {
		seat.HerdrTerminalID = "fixture-" + seat.HerdrPane
	}
	if err := db.PutSeat(context.Background(), seat); err != nil {
		t.Fatal(err)
	}
	if !alive {
		return seat
	}
	if err := os.MkdirAll(filepath.Join(values.ProcRoot, "42"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(values.ProcRoot, "stat"), []byte("btime 1000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for pid, parent := range map[int]int{41: 1, hostPID: 41} {
		dir := filepath.Join(values.ProcRoot, fmt.Sprint(pid))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		fields := strings.Fields("S 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 100")
		fields[1] = fmt.Sprint(parent)
		if err := os.WriteFile(
			filepath.Join(dir, "stat"),
			[]byte(fmt.Sprintf("%d (pfm) %s", pid, strings.Join(fields, " "))),
			0o600,
		); err != nil {
			t.Fatal(err)
		}
		argv := "/bin/sh\x00"
		if pid == hostPID {
			argv = "/fixture/pfm\x00internal\x00seat-host\x00" + seat.SeatID + "\x00"
		}
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(argv), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return seat
}

// nativeChatCallerHostsChat seats another chat in the caller's pane, so a
// live open from it views by focus and moves nothing.
func nativeChatCallerHostsChat(t *testing.T, db *fleetdb.Store, socket, pane string) {
	t.Helper()
	workspace, _, _ := strings.Cut(pane, ":")
	seat := fleetdb.Seat{
		SeatID: "caller-seat", SessionID: "11111111-1111-4111-8111-111111111111", Engine: string(pfmengine.Claude),
		Backend: "herdr", HerdrSocket: socket, HerdrPane: pane, HerdrWorkspace: workspace, State: "live",
	}
	nativeChatHost(t, db, seat, true, 43)
}

func nativeChatProof(req nativeChatRequest, pane string) (any, string, bool) {
	var requested string
	_ = json.Unmarshal(req.Params["pane_id"], &requested)
	if requested == "" {
		requested = pane
	}
	switch req.Method {
	case "pane.get":
		return testjail.HerdrPaneInfo(requested), "", true
	case "pane.list":
		info := testjail.HerdrPaneInfo(pane)["pane"].(map[string]any)
		info["terminal_id"] = "fixture-w6:p3"
		panes := []any{info}
		if caller := os.Getenv("HERDR_PANE_ID"); caller != "" && caller != pane {
			panes = append(panes, testjail.HerdrPaneInfo(caller)["pane"])
		}
		return map[string]any{"type": "pane_list", "panes": panes}, "", true
	case "pane.process_info":
		return map[string]any{
			"type": "pane_process_info",
			"process_info": map[string]any{
				"pane_id":              requested,
				"shell_pid":            41,
				"foreground_processes": []any{map[string]any{"pid": os.Getpid()}},
			},
		}, "", true
	}
	return nil, "", false
}

// plantNativeReloadFiles writes seatID's reload schedule record and log into
// sidDir, as a native /pfm:reload leaves them, and returns their paths.
func plantNativeReloadFiles(t *testing.T, sidDir, seatID string) []string {
	t.Helper()
	if err := os.MkdirAll(sidDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var planted []string
	for _, suffix := range []string{".pid", ".log"} {
		path := filepath.Join(sidDir, paths.SIDReloadHerdrPrefix+seatID+suffix)
		if err := os.WriteFile(path, []byte("1 1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		planted = append(planted, path)
	}
	return planted
}

// assertNativeReloadRecordRetired checks a retired seat's reload schedule
// record is gone while its reload log stays as the last reload's evidence.
func assertNativeReloadRecordRetired(t *testing.T, planted []string) {
	t.Helper()
	for _, path := range planted {
		_, err := os.Stat(path)
		if gone, wantGone := os.IsNotExist(err), strings.HasSuffix(path, ".pid"); gone != wantGone {
			t.Fatalf("retired seat's reload file %s gone=%t (stat err=%v), want gone=%t", path, gone, err, wantGone)
		}
	}
}
