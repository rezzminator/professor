package resolve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func TestWhoamiHerdrRequiresPersistedSeatAndEngineAncestor(t *testing.T) {
	for _, tc := range []struct {
		name  string
		store bool
		pid   int
		want  bool
	}{
		{"malformed-pid", false, 0, false}, {"direct-terminal-ambiguous", true, 40, false}, {"own-lost", true, 40, false}, {"stale-tmux", true, 40, true}, {"history-failed", true, 40, true}, {"history-lost", true, 40, true}, {"history-dead-host", true, 40, true}, {"history-live-host", true, 40, false}, {"live-terminal-ambiguous", true, 40, false}, {"verified", true, 40, true}, {"legacy-live", true, 40, true}, {"legacy-recycled", true, 40, false}, {"saved-host-dead", true, 40, false}, {"saved-host-argv", true, 40, false}, {"saved-host-reused", true, 40, false}, {"moved", true, 40, true}, {"canonical-env", true, 40, true}, {"stale-alias-row", true, 40, true}, {"recycled", true, 40, false}, {"unnamed", true, 40, true}, {"unrelated", true, 88, false}, {"unrecorded", false, 40, false}, {"seatless-unreachable", false, 40, false}, {"seatless-gone", false, 40, false}, {"recorded-probe-failed", true, 40, false}, {"omitted", true, 0, false}, {"empty", true, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testjail.Fleet(t)
			proc := t.TempDir()
			t.Setenv(paths.EnvProcRoot, proc)
			argv := "pfm\x00internal\x00seat-host\x00seat1\x00"
			if tc.name == "legacy-recycled" || tc.name == "saved-host-argv" {
				argv = "claude\x00"
			}
			start := "9"
			if tc.name == "saved-host-reused" {
				start = "10"
			}
			files := map[string]string{
				"stat":       "btime 1000000000\n",
				"10/stat":    "10 (sh) S 1 " + strings.Repeat("0 ", 17) + "3 0\n",
				"20/stat":    "20 (pfm) S 10 " + strings.Repeat("0 ", 17) + start + " 0\n",
				"20/cmdline": argv,
			}
			for name, body := range files {
				path := filepath.Join(proc, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "saved-host-dead" {
				if err := os.RemoveAll(filepath.Join(proc, "20")); err != nil {
					t.Fatal(err)
				}
			}
			socket := filepath.Join(testjail.ShortRoot(t), "herdr.sock")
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
					func() {
						defer func() { _ = conn.Close() }()
						var req struct {
							ID     string `json:"id"`
							Method string `json:"method"`
						}
						if json.NewDecoder(conn).Decode(&req) != nil {
							return
						}
						if tc.name == "seatless-unreachable" || tc.name == "recorded-probe-failed" {
							return
						}
						if tc.name == "seatless-gone" {
							_ = json.NewEncoder(conn).
								Encode(map[string]any{"id": req.ID, "error": map[string]string{"code": "pane_not_found", "message": "gone"}})
							return
						}
						canonical := "w6:p3"
						if tc.name == "moved" || tc.name == "canonical-env" || tc.name == "stale-alias-row" ||
							strings.HasPrefix(tc.name, "history-") ||
							tc.name == "live-terminal-ambiguous" {
							canonical = "w9:p2"
						}
						if req.Method == "pane.get" || req.Method == "pane.list" {
							body := testjail.HerdrPaneInfo(canonical)
							body["pane"].(map[string]any)["terminal_id"] = "own-terminal"
							if tc.name == "recycled" {
								body["pane"].(map[string]any)["terminal_id"] = "other-terminal"
							}
							if req.Method == "pane.list" {
								body = map[string]any{"type": "pane_list", "panes": []any{body["pane"]}}
							}
							_ = json.NewEncoder(conn).Encode(map[string]any{"id": req.ID, "ok": true, "result": body})
							return
						}
						if tc.name == "omitted" || tc.name == "empty" || tc.name == "malformed-pid" {
							processes := ""
							if tc.name == "empty" {
								processes = `,"foreground_processes":[]`
							}
							if tc.name == "malformed-pid" {
								processes = `,"foreground_processes":[{}]`
							}
							_, _ = fmt.Fprintf(
								conn,
								`{"id":%q,"ok":true,"result":{"type":"pane_process_info","process_info":{"pane_id":"w6:p3"%s}}}`+"\n",
								req.ID,
								processes,
							)
							return
						}
						_, _ = fmt.Fprintf(
							conn,
							`{"id":%q,"ok":true,"result":{"type":"pane_process_info","process_info":{"pane_id":%q,"shell_pid":10,"foreground_processes":[{"pid":%d,"argv0":"claude"}]}}}`+"\n",
							req.ID,
							canonical,
							tc.pid,
						)
					}()
				}
			}()
			t.Setenv("TMUX", "")
			if tc.name == "stale-tmux" {
				t.Setenv("TMUX", "/tmp/dead,1,0")
				t.Setenv("TMUX_PANE", "%3")
			}
			t.Setenv("TMUX_PANE", "")
			if tc.name == "stale-tmux" {
				t.Setenv("TMUX_PANE", "%3")
			}
			t.Setenv("HERDR_ENV", "1")
			t.Setenv("HERDR_SOCKET_PATH", socket)
			if tc.name == "unrecorded" {
				t.Setenv(ClaudeSessionEnv, "not-yet-registered")
			}
			t.Setenv("HERDR_PANE_ID", "w6:p3")
			if tc.name == "canonical-env" || strings.HasPrefix(tc.name, "history-") ||
				tc.name == "live-terminal-ambiguous" {
				t.Setenv("HERDR_PANE_ID", "w9:p2")
			}
			values, err := paths.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			state := fleetdb.OpenSharedState(context.Background(), values)
			t.Cleanup(func() {
				if err := state.Close(); err != nil {
					t.Error(err)
				}
			})
			name, session := "REVIEW", "REVIEW"
			seatState := "live"
			if tc.name == "own-lost" {
				seatState = "lost"
			}
			if tc.name == "unnamed" {
				// An unnamed seat answers to its durable handle, the address
				// call and status resolve; a bare seat id resolves nowhere.
				name, session = "", SeatPrefix+"seat1"
			}
			if tc.store {
				terminal := "own-terminal"
				if strings.HasPrefix(tc.name, "legacy-") {
					terminal = ""
				}
				host, start := 0, uint64(0)
				if strings.HasPrefix(tc.name, "saved-host-") {
					host, start = 20, 9
				}
				if err := state.PutSeat(
					context.Background(),
					fleetdb.Seat{
						State:           seatState,
						SeatID:          "seat1",
						SessionID:       "sid1",
						Engine:          "cc",
						Backend:         "herdr",
						HerdrSocket:     socket,
						HerdrPane:       "w6:p3",
						HerdrWorkspace:  "w6",
						HerdrTerminalID: terminal,
						SeatHostPID:     host, SeatHostStart: start,
						Name: name,
					},
				); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "stale-alias-row" {
				own, ok, err := state.Seat(context.Background(), "seat1")
				if err != nil || !ok {
					t.Fatalf("own seat %v", err)
				}
				before := own
				own.HerdrPane = "w9:p2"
				own.HerdrWorkspace = "w9"
				if err := state.UpdateSeat(context.Background(), before, own); err != nil {
					t.Fatal(err)
				}
				other := before
				other.SeatID = "seat2"
				other.SessionID = "sid2"
				other.HerdrTerminalID = "other-terminal"
				if err := state.PutSeat(context.Background(), other); err != nil {
					t.Fatal(err)
				}
			}
			if strings.HasPrefix(tc.name, "history-") || tc.name == "live-terminal-ambiguous" ||
				tc.name == "direct-terminal-ambiguous" {
				own, ok, err := state.Seat(context.Background(), "seat1")
				if err != nil || !ok {
					t.Fatal(err)
				}
				other := own
				other.SeatID = "historical"
				other.SessionID = "old"
				other.HerdrPane = "w2:p8"
				other.State = "failed"
				if tc.name == "history-lost" {
					other.State = "lost"
				}
				if tc.name == "history-dead-host" {
					other.SeatHostPID = 30
					other.SeatHostStart = 9
				}
				if tc.name == "history-live-host" {
					other.SeatHostPID = 20
					other.SeatHostStart = 9
				}
				if tc.name == "live-terminal-ambiguous" || tc.name == "direct-terminal-ambiguous" {
					other.State = "live"
				}
				if err := state.PutSeat(context.Background(), other); err != nil {
					t.Fatal(err)
				}
			}
			var namer SessionNamer
			if tc.name == "stale-tmux" {
				namer = erroringNamer{err: &exec.ExitError{Stderr: []byte("no server running on /tmp/dead")}}
			}
			selfPID := 99
			if tc.name == "unrecorded" || tc.name == "own-lost" {
				selfPID = 40
			}
			identifier, err := NewWhoami(
				WhoamiDependencies{
					Namer:     namer,
					Processes: fakeProcTree{parents: map[int]int{99: 40, 40: 20, 20: 10, 10: 1}},
					SelfPID:   selfPID,
					TmuxDir:   t.TempDir(),
				},
			)
			if err != nil {
				t.Fatal(err)
			}
			identity, err := identifier.Identify(context.Background())
			if tc.name == "own-lost" {
				if !errors.Is(err, ErrNotRegistered) || !strings.Contains(err.Error(), "seat1 is lost") ||
					!identity.Fronted {
					t.Fatalf("lost pane identity=%+v err=%v", identity, err)
				}
				return
			}
			if tc.name == "malformed-pid" {
				if err == nil || errors.Is(err, ErrNotInChat) {
					t.Fatalf("malformed pid became absence: %+v %v", identity, err)
				}
				return
			}
			if tc.name == "unrecorded" {
				if !errors.Is(err, ErrNotRegistered) || identity.Backend != "herdr" || identity.Pane != "w6:p3" ||
					!identity.Fronted {
					t.Fatalf("unregistered pane lost location: identity=%+v err=%v", identity, err)
				}
				return
			}
			if tc.name == "seatless-unreachable" {
				if err == nil || errors.Is(err, ErrNotInChat) {
					t.Fatalf("failed read rendered as absence: identity=%+v err=%v", identity, err)
				}
				return
			}
			if tc.name == "recycled" {
				if !errors.Is(err, ErrNotRegistered) {
					t.Fatalf("recycled pane: %+v %v", identity, err)
				}
				return
			}
			if tc.name == "live-terminal-ambiguous" || tc.name == "direct-terminal-ambiguous" ||
				tc.name == "history-live-host" {
				if !errors.Is(err, ErrAmbiguous) {
					t.Fatalf("owners: identity=%+v err=%v", identity, err)
				}
				return
			}
			if !tc.want {
				// A proved death reads as a pane with no chat, as a lost seat does.
				if tc.name == "saved-host-dead" || tc.name == "saved-host-reused" {
					const dead = "resolve: caller not registered: " +
						"look up the caller: herdr caller seat seat1 supervisor is dead"
					if !errors.Is(err, ErrNotRegistered) || err.Error() != dead || identity.Backend != "herdr" ||
						identity.Pane != "w6:p3" || identity.SeatID != "" || identity.Session != "" || identity.ID != "" {
						t.Fatalf("dead supervisor: identity=%+v err=%v, want %q", identity, err, dead)
					}
					// The lookup only reads: retiring the row belongs to a scan or a birth.
					row, ok, e := state.Seat(context.Background(), "seat1")
					if e != nil || !ok || row.State != "live" {
						t.Fatalf("dead supervisor's row: %+v %v %v, want state live", row, ok, e)
					}
					return
				}
				if errors.Is(err, ErrNotRegistered) {
					t.Fatalf("unproved owner read as no chat: identity=%+v err=%v", identity, err)
				}
				if tc.name == "omitted" {
					if err == nil || !strings.Contains(err.Error(), "foreground_processes missing or null") {
						t.Fatalf("missing process probe rendered as no seat: identity=%+v err=%v", identity, err)
					}
					return
				}
				if tc.name == "legacy-recycled" || strings.HasPrefix(tc.name, "saved-host-") ||
					tc.name == "recorded-probe-failed" || tc.name == "history-live-host" || tc.name == "live-terminal-ambiguous" {
					if err == nil {
						t.Fatalf("unproved supervisor adopted legacy/durable row: identity=%+v", identity)
					}
					row, ok, e := state.Seat(context.Background(), "seat1")
					if e != nil || !ok || tc.name == "legacy-recycled" && row.HerdrTerminalID != "" {
						t.Fatalf("unproved row mutated: %+v %v", row, e)
					}
					return
				}
				if !errors.Is(err, ErrNotInChat) {
					t.Fatalf("identity=%+v err=%v", identity, err)
				}
				return
			}
			if err != nil || identity.Backend != "herdr" || identity.SeatID != "seat1" || identity.ID != "sid1" ||
				identity.Session != session ||
				identity.SocketPath != socket ||
				identity.Pane != map[bool]string{true: "w9:p2", false: "w6:p3"}[tc.name == "moved" || tc.name == "canonical-env" || tc.name == "stale-alias-row" || strings.HasPrefix(tc.name, "history-") || tc.name == "live-terminal-ambiguous"] {
				t.Fatalf("identity=%+v err=%v", identity, err)
			}
			row, ok, e := state.Seat(context.Background(), "seat1")
			if e != nil || !ok || row.HerdrPane != identity.Pane {
				t.Fatalf("canonical row=%+v err=%v", row, e)
			}
		})
	}
}

func TestHerdrCallerTimeoutIsFailedRead(t *testing.T) {
	testjail.Fleet(t)
	socket := filepath.Join(testjail.ShortRoot(t), "herdr.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	ctx, cancel := context.WithCancel(testwait.Context(t))
	defer cancel()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		// The caller gives up once the server has read its request and said nothing.
		var request [1]byte
		if _, err := conn.Read(request[:]); err == nil {
			cancel()
		}
		_, _ = io.Copy(io.Discard, conn)
	}()
	identifier, err := NewWhoami(
		WhoamiDependencies{
			Environment: &WhoamiEnvironment{HerdrSocket: socket, HerdrPane: "wC:p24"},
			SelfPID:     4100,
			Processes:   fakeProcTree{parents: map[int]int{4100: 1}},
			TmuxDir:     t.TempDir(),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = identifier.Identify(ctx)
	if err == nil || !strings.Contains(err.Error(), "look up the caller: herdr pane wC:p24:") ||
		errors.Is(err, ErrNotInChat) ||
		errors.Is(err, ErrNotRegistered) ||
		errors.Is(err, ErrAmbiguous) {
		t.Fatalf("failed read=%v", err)
	}
}

func TestHerdrCallerDeadlineWrapsItsCause(t *testing.T) {
	identifier, err := NewWhoami(
		WhoamiDependencies{
			Environment: &WhoamiEnvironment{HerdrSocket: filepath.Join(t.TempDir(), "herdr.sock"), HerdrPane: "wC:p24"},
			Processes:   fakeProcTree{parents: map[int]int{4100: 1}},
			SelfPID:     4100,
			TmuxDir:     t.TempDir(),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = identifier.Identify(testwait.Expired())
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrNotInChat) {
		t.Fatalf("deadline lost: %v", err)
	}
}

// TestWhoamiHerdrMovedPane pins the caller identity of a chat whose pane pfm
// moved: its processes keep the birth HERDR_PANE_ID, which Herdr answers
// pane_not_found for. A seat whose supervisor is an ancestor names the pane
// (nothing goes to the dead id); a seatless caller is found again by process;
// a seat table that cannot be read is an error, never "not in a chat"; a state
// file at an older schema is migrated, as the seat lookup that follows would.
func TestWhoamiHerdrMovedPane(t *testing.T) {
	for _, tc := range []string{"moved-seat", "older-state", "seatless", "broken-state"} {
		t.Run(tc, func(t *testing.T) {
			testjail.Fleet(t)
			// The older-state migration's backup bounds its checkpoint on the
			// process clock; a fake keeps that bound off the real clock.
			testwait.ProcessClock(t, clock.NewFake(time.Unix(0, 0)))
			proc := t.TempDir()
			t.Setenv(paths.EnvProcRoot, proc)
			for name, body := range map[string]string{
				"stat":       "btime 1000000000\n",
				"10/stat":    "10 (sh) S 1 " + strings.Repeat("0 ", 17) + "3 0\n",
				"20/stat":    "20 (pfm) S 10 " + strings.Repeat("0 ", 17) + "9 0\n",
				"20/cmdline": "pfm\x00internal\x00seat-host\x00seat1\x00",
			} {
				path := filepath.Join(proc, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			socket := filepath.Join(testjail.ShortRoot(t), "herdr.sock")
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = listener.Close() })
			asked := make(chan string, 64)
			go func() {
				for {
					conn, err := listener.Accept()
					if err != nil {
						return
					}
					func() {
						defer func() { _ = conn.Close() }()
						var req struct {
							ID     string            `json:"id"`
							Method string            `json:"method"`
							Params map[string]string `json:"params"`
						}
						if json.NewDecoder(conn).Decode(&req) != nil {
							return
						}
						asked <- req.Method + " " + req.Params["pane_id"]
						info := testjail.HerdrPaneInfo("w9:p2")
						info["pane"].(map[string]any)["terminal_id"] = "own-terminal"
						var result any = info
						switch {
						case req.Params["pane_id"] == "w6:p3":
							_ = json.NewEncoder(conn).Encode(map[string]any{
								"id": req.ID, "error": map[string]string{"code": "pane_not_found", "message": "gone"},
							})
							return
						case req.Method == "pane.list":
							result = map[string]any{"type": "pane_list", "panes": []any{info["pane"]}}
						case req.Method == "pane.process_info":
							result = map[string]any{"type": "pane_process_info", "process_info": map[string]any{
								"pane_id": "w9:p2", "shell_pid": 10,
								"foreground_processes": []any{map[string]any{"pid": 40, "argv0": "claude"}},
							}}
						}
						_ = json.NewEncoder(conn).Encode(map[string]any{"id": req.ID, "ok": true, "result": result})
					}()
				}
			}()
			t.Setenv("TMUX", "")
			t.Setenv("TMUX_PANE", "")
			t.Setenv("HERDR_ENV", "1")
			t.Setenv("HERDR_SOCKET_PATH", socket)
			t.Setenv("HERDR_PANE_ID", "w6:p3")
			values, err := paths.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			if tc == "broken-state" {
				if err := os.MkdirAll(filepath.Dir(values.StateDB), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(values.StateDB, []byte("not a database"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc == "moved-seat" || tc == "older-state" {
				state := fleetdb.OpenSharedState(context.Background(), values)
				err := state.PutSeat(context.Background(), fleetdb.Seat{
					State: "live", SeatID: "seat1", SessionID: "sid1", Engine: "cc", Backend: "herdr",
					HerdrSocket: socket, HerdrPane: "w9:p2", HerdrWorkspace: "w9", HerdrTerminalID: "own-terminal",
					SeatHostPID: 20, SeatHostStart: 9, Name: "moved",
				})
				if err = errors.Join(err, state.Close()); err != nil {
					t.Fatal(err)
				}
			}
			if tc == "older-state" {
				db, err := sqlitedb.OpenReadWrite(values.StateDB, time.Second)
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.Exec(fmt.Sprintf("PRAGMA user_version=%d", fleetdb.SchemaVersion-1))
				if err = errors.Join(err, db.Close()); err != nil {
					t.Fatal(err)
				}
			}
			identifier, err := NewWhoami(WhoamiDependencies{
				Processes: fakeProcTree{parents: map[int]int{99: 40, 40: 20, 20: 10, 10: 1}},
				SelfPID:   99,
				TmuxDir:   t.TempDir(),
			})
			if err != nil {
				t.Fatal(err)
			}
			identity, err := identifier.Identify(context.Background())
			close(asked)
			var requests []string
			for request := range asked {
				requests = append(requests, request)
			}
			switch tc {
			case "moved-seat", "older-state":
				if err != nil || identity.SeatID != "seat1" || identity.Pane != "w9:p2" ||
					identity.HerdrWorkspace != "w9" {
					t.Fatalf("moved chat identity=%+v err=%v requests=%v", identity, err, requests)
				}
				for _, request := range requests {
					if strings.HasSuffix(request, " w6:p3") {
						t.Fatalf("moved chat asked its dead birth pane: %v", requests)
					}
				}
			case "seatless":
				if !errors.Is(err, ErrNotRegistered) || identity.Pane != "w9:p2" || identity.HerdrWorkspace != "w9" {
					t.Fatalf(
						"seatless caller not found by process: identity=%+v err=%v requests=%v",
						identity,
						err,
						requests,
					)
				}
			case "broken-state":
				if err == nil || errors.Is(err, ErrNotInChat) || !strings.Contains(err.Error(), "Herdr seat") {
					t.Fatalf("unreadable seat table rendered as %+v / %v", identity, err)
				}
			}
		})
	}
}
