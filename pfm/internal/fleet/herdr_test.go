package fleet

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestNativeSeatsAcrossFleetViews(t *testing.T) {
	for _, cached := range []bool{false, true} {
		for _, tc := range []struct {
			name string
			view compose.View
			want []string
		}{
			{"default", compose.DefaultView, []string{"live", "lost", "failed"}},
			{"killed", compose.KilledView, []string{"hidden"}},
			{"all", compose.AllView, []string{"live", "hidden", "lost", "failed"}},
		} {
			t.Run(fmt.Sprintf("cached=%t/%s", cached, tc.name), func(t *testing.T) {
				testjail.Fleet(t)
				values, err := config.ResolvePaths()
				if err != nil {
					t.Fatal(err)
				}
				ctx := context.Background()
				state := fleetdb.OpenSharedState(ctx, values)
				t.Cleanup(func() {
					if err := state.Close(); err != nil {
						t.Error(err)
					}
				})
				// A socket file nothing listens on: Herdr cannot be read, never proved gone.
				dead := filepath.Join(values.Home, "dead.sock")
				listener, err := net.Listen("unix", dead)
				if err != nil {
					t.Fatal(err)
				}
				listener.(*net.UnixListener).SetUnlinkOnClose(false)
				if err := listener.Close(); err != nil {
					t.Fatal(err)
				}
				for _, item := range []struct{ id, name, state string }{
					{"live", "REVIEW", "live"},
					{"hidden", "_KILL_hidden", "live"},
					{"lost", "LOST", "lost"},
					{"failed", "FAILED", "failed"},
					// "gone" is lost and its transcript with it: nothing to resume, so it lists nowhere.
					{"gone", "GONE", "lost"},
				} {
					err := state.PutSeat(
						ctx,
						fleetdb.Seat{
							SeatID:      item.id,
							SessionID:   item.id,
							Engine:      "cc",
							Backend:     "herdr",
							State:       item.state,
							Name:        item.name,
							HerdrSocket: dead,
							HerdrPane:   "w6:" + item.id,
							LostNote:    "engine exited",
						},
					)
					if err != nil {
						t.Fatal(err)
					}
				}
				db, err := store.Open()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := db.Close(); err != nil {
						t.Error(err)
					}
				})
				for _, id := range []string{"lost", "failed"} {
					seedNativeTranscript(ctx, t, db, values, id)
				}
				request := Request{View: tc.view, ReadOnly: true}
				var result Result
				if cached {
					result, err = ScanCached(ctx, db, request)
				} else {
					result, err = Scan(ctx, db, request, &bytes.Buffer{})
				}
				if err != nil {
					t.Fatal(err)
				}
				got := map[string]compose.Row{}
				for _, row := range result.Output.Rows {
					if row.Backend == "herdr" {
						got[row.SeatID] = row
					}
				}
				if len(got) != len(tc.want) {
					t.Fatalf("native rows=%+v; want seats=%v", got, tc.want)
				}
				for _, id := range tc.want {
					row, ok := got[id]
					if !ok {
						t.Fatalf("native seat %s missing from %+v", id, got)
					}
					if row.BackendError == "" {
						t.Errorf("native error lost: %+v", row)
					}
					if row.Killed != (id == "hidden") {
						t.Errorf("canonical hidden classification=%+v", row)
					}
					if (id == "lost" || id == "failed") && row.Kind != compose.ResumeClaude {
						t.Errorf("non-live seat is addressable: %+v", row)
					}
				}
				if len(result.Errors) != 2 || !strings.Contains(strings.Join(result.Errors, " "), "HERDR UNREACHABLE") {
					t.Errorf("errors=%v, want only the two live probe failures", result.Errors)
				}
			})
		}
	}
}

func TestNativeDurableDiagnosticsDoNotFailListing(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprintf("cached=%t", cached), func(t *testing.T) {
			testjail.Fleet(t)
			values, err := config.ResolvePaths()
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			state := fleetdb.OpenSharedState(ctx, values)
			t.Cleanup(func() {
				if err := state.Close(); err != nil {
					t.Error(err)
				}
			})
			for _, status := range []string{"failed", "lost"} {
				if err := state.PutSeat(
					ctx,
					fleetdb.Seat{
						SeatID:    status,
						SessionID: status,
						Engine:    "cc",
						Backend:   "herdr",
						State:     status,
						Name:      status,
						LostNote:  "engine exited",
					},
				); err != nil {
					t.Fatal(err)
				}
			}
			db, err := store.Open()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			})
			for _, status := range []string{"failed", "lost"} {
				seedNativeTranscript(ctx, t, db, values, status)
			}
			request := Request{View: compose.DefaultView, ReadOnly: true}
			var result Result
			if cached {
				result, err = ScanCached(ctx, db, request)
			} else {
				result, err = Scan(ctx, db, request, &bytes.Buffer{})
			}
			if err != nil {
				t.Fatal(err)
			}
			diagnostics := 0
			for _, row := range result.Output.Rows {
				if row.Backend == "herdr" {
					diagnostics++
					if !strings.Contains(row.BackendError, "engine exited") || row.Kind != compose.ResumeClaude {
						t.Errorf("durable diagnostic lost: %+v", row)
					}
				}
			}
			if diagnostics != 2 || len(result.Errors) != 0 {
				t.Fatalf(
					"durable diagnostics=%d scan errors=%v; want two visible rows and successful listing",
					diagnostics,
					result.Errors,
				)
			}
		})
	}
}

func TestNativeReadFailurePreservesFleetRows(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprintf("cached=%t", cached), func(t *testing.T) {
			testjail.Fleet(t)
			ctx := context.Background()
			values, err := config.ResolvePaths()
			if err != nil {
				t.Fatal(err)
			}
			db, err := store.Open()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			})
			transcript := filepath.Join(values.Roots["cc"][0], "healthy.jsonl")
			body := "{\"type\":\"custom-title\",\"customTitle\":\"HEALTHY\"}\n" +
				"{\"type\":\"user\",\"message\":{\"content\":\"keep this healthy chat\"}}\n"
			if err := os.WriteFile(transcript, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := db.UpsertTranscript(
				ctx,
				store.Transcript{
					UUID:        "healthy",
					Path:        transcript,
					Size:        int64(len(body)),
					PromptCount: 1,
					CustomTitle: "HEALTHY",
				},
			); err != nil {
				t.Fatal(err)
			}
			runtime := config.Runtime{Config: config.Defaults(values.Home, values.Roots["cc"]), Paths: values}
			scan := func() (Result, error) {
				request := Request{View: compose.DefaultView, ReadOnly: true, Runtime: &runtime}
				if cached {
					return ScanCached(ctx, db, request)
				}
				return Scan(ctx, db, request, &bytes.Buffer{})
			}
			before, err := scan()
			if err != nil {
				t.Fatal(err)
			}
			find := func(result Result) compose.Row {
				for _, row := range result.Output.Rows {
					if row.ID == "healthy" {
						return row
					}
				}
				return compose.Row{}
			}
			if find(before).Name != "HEALTHY" {
				t.Fatalf("missing healthy baseline: %+v", before.Output.Rows)
			}
			blocker := filepath.Join(values.Home, "blocker")
			if err := os.WriteFile(blocker, []byte("file"), 0o600); err != nil {
				t.Fatal(err)
			}
			runtime.Paths.StateDB = filepath.Join(blocker, "state.db")
			after, err := scan()
			if err != nil {
				t.Fatalf("native DB failure discarded healthy fleet: %v", err)
			}
			if find(after).Name != "HEALTHY" || find(after).Path != transcript {
				t.Fatalf("native DB failure omitted healthy row: %+v", after.Output.Rows)
			}
			if len(after.Errors) != 1 || !strings.Contains(after.Errors[0], "durable seats") {
				t.Fatalf("native DB failure not explicit: %v", after.Errors)
			}
		})
	}
}

// The production scan tail accepts an already gathered snapshot. This is a unit
// fixture, not a real tmux server or an injected Gather implementation.
func TestNativeReadFailurePreservesLiveTmuxSnapshot(t *testing.T) {
	home := t.TempDir()
	blocker := filepath.Join(home, "blocker")
	if err := os.WriteFile(blocker, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	environment := Env{
		Paths:  paths.Values{Home: home, StateDB: filepath.Join(blocker, "state.db")},
		Config: config.Defaults(home, nil),
	}
	transcript := filepath.Join(home, "healthy.jsonl")
	data := Data{
		Transcripts: []store.Transcript{
			{UUID: "healthy", Path: transcript, PromptCount: 3, Size: 42, CustomTitle: "HEALTHY"},
		},
	}
	live := gather.Snapshot{
		Panes: []gather.ProbePane{{Socket: "cc-1-2-3", PaneID: "%0"}},
		Crumbs: []gather.Crumb{
			{Filename: "cc-1-2-3.%0", TranscriptPath: transcript, Socket: "cc-1-2-3", PaneID: "%0"},
		},
		ClaudeProcesses: []gather.ClaudeProcess{{Socket: "cc-1-2-3"}},
	}
	output, failures := composeNativeFleet(
		context.Background(),
		nil,
		environment,
		Request{View: compose.DefaultView, ReadOnly: true},
		data,
		live,
		startNativeSeats(context.Background(), environment, Request{View: compose.DefaultView, ReadOnly: true})(),
	)
	if len(failures) != 1 || !strings.Contains(failures[0], "durable seats") {
		t.Fatalf("native DB failure not explicit beside live snapshot: %v", failures)
	}
	for _, row := range output.Rows {
		if row.ID == "healthy" {
			if row.Kind != compose.LiveClaude || row.Socket != "cc-1-2-3" || row.PaneID != "%0" ||
				row.Name != "HEALTHY" {
				t.Fatalf("healthy live tmux address changed: %+v", row)
			}
			return
		}
	}
	t.Fatalf("native DB error omitted healthy live tmux row: %+v", output.Rows)
}

// One seat whose store read fails must cost only that seat's enrichment: the
// loaded rows and every other seat survive, and the error names the seat.
func TestComposeNativeKeepsTheRowsPastAnUnreadableSeat(t *testing.T) {
	testjail.Fleet(t)
	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	loaded := Data{
		CachedCounts: &store.CachedCounts{},
		Transcripts:  []store.Transcript{{UUID: "claude-chat", CustomTitle: "LOADED"}},
	}
	native := []gather.HerdrSeat{
		{Seat: fleetdb.Seat{
			SeatID: "seat-claude", SessionID: "claude-chat", Engine: "cc", Backend: "herdr", State: liveSeat,
		}},
		{Seat: fleetdb.Seat{
			SeatID: "seat-codex", SessionID: "codex-thread", Engine: "cx", Backend: "herdr", State: liveSeat,
		}},
	}
	output, err := ComposeNative(
		context.Background(),
		database,
		Env{Config: config.Defaults(t.TempDir(), nil)},
		compose.DefaultView,
		loaded,
		gather.Snapshot{},
		native,
	)
	want := `native seat seat-codex rollout: query rollout "codex-thread": sql: database is closed`
	if err == nil || err.Error() != want {
		t.Fatalf("ComposeNative() error = %v, want %q", err, want)
	}
	var seats []string
	for index := range output.Rows {
		row := output.Rows[index]
		if row.SeatID != "" {
			seats = append(seats, row.SeatID+" "+row.Kind.String()+" "+row.Name)
		}
	}
	slices.Sort(seats)
	wantSeats := []string{"seat-claude live-claude LOADED", "seat-codex live-codex "}
	if !slices.Equal(seats, wantSeats) {
		t.Fatalf("ComposeNative() seat rows = %q, want %q", seats, wantSeats)
	}
	// The failed read marks only its seat: its record is unknown, never absent.
	unread := []bool{native[0].TranscriptUnread, native[1].TranscriptUnread}
	if !slices.Equal(unread, []bool{false, true}) {
		t.Fatalf("TranscriptUnread of seat-claude, seat-codex = %v, want [false true]", unread)
	}
}

func TestReadOnlyNativeScanDoesNotCreateState(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprint(cached), func(t *testing.T) {
			testjail.Fleet(t)
			values, err := config.ResolvePaths()
			if err != nil {
				t.Fatal(err)
			}
			db, err := store.Open()
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			}()
			runtime := config.Runtime{Config: config.Defaults(values.Home, values.Roots["cc"]), Paths: values}
			runtime.Paths.StateDB = filepath.Join(t.TempDir(), "absent", "state.db")
			request := Request{View: compose.DefaultView, ReadOnly: true, Runtime: &runtime}
			if cached {
				_, err = ScanCached(context.Background(), db, request)
			} else {
				_, err = Scan(context.Background(), db, request, &bytes.Buffer{})
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Dir(runtime.Paths.StateDB)); !os.IsNotExist(err) {
				t.Fatalf("read-only native scan created state directory: %v", err)
			}
		})
	}
}

// The seat of a tmux chat whose server died goes: one that died at its launch ran no SessionEnd to drop it.
func TestNativeSeatsDropsTheTmuxSeatOfADeadServer(t *testing.T) {
	for readOnly, want := range map[bool][]string{false: {"cc-listening"}, true: {"cc-gone", "cc-listening"}} {
		t.Run(fmt.Sprintf("read-only=%t", readOnly), func(t *testing.T) {
			testjail.Fleet(t)
			values, err := config.ResolvePaths()
			if err != nil {
				t.Fatal(err)
			}
			ctx, root := context.Background(), testjail.ShortRoot(t)
			listener, err := net.Listen("unix", filepath.Join(root, "cc-listening"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = listener.Close() })
			state := fleetdb.OpenSharedState(ctx, values)
			t.Cleanup(func() { _ = state.Close() })
			for _, id := range []string{"cc-gone", "cc-listening"} {
				if err := state.PutSeat(ctx, fleetdb.Seat{
					SeatID:     id,
					SessionID:  id,
					Engine:     "cc",
					Backend:    "tmux",
					State:      "live",
					TmuxSocket: filepath.Join(root, id),
				}); err != nil {
					t.Fatal(err)
				}
			}
			if _, failures, err := NativeSeats(ctx, values, readOnly); err != nil || len(failures) != 0 {
				t.Fatalf("NativeSeats() failures %q, err %v", failures, err)
			}
			seats, err := state.Seats(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var kept []string
			for _, seat := range seats {
				kept = append(kept, seat.SeatID)
			}
			if !slices.Equal(kept, want) {
				t.Fatalf("seats after the listing = %q, want %q", kept, want)
			}
		})
	}
}

// A positively dead seat beside a healthy one must not fail the listing, nor
// present as live; the healthy seat keeps its live address.
func TestNativeDeadSeatDoesNotFailListing(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		for _, cached := range []bool{false, true} {
			t.Run(fmt.Sprintf("read-only=%t/cached=%t", readOnly, cached), func(t *testing.T) {
				testjail.Fleet(t)
				proc := t.TempDir()
				t.Setenv(paths.EnvProcRoot, proc)
				ticks := " " + strings.Repeat("0 ", 17)
				for name, body := range map[string]string{
					"stat":       "btime 1000000000\n",
					"10/stat":    "10 (sh) S 1" + ticks + "3 0\n",
					"20/stat":    "20 (pfm) S 10" + ticks + "9 0\n",
					"20/cmdline": "pfm\x00internal\x00seat-host\x00healthy\x00",
					"50/stat":    "50 (pfm) S 1" + ticks + "9 0\n",
					"50/cmdline": "pfm\x00internal\x00seat-host\x00ending\x00",
				} {
					path := filepath.Join(proc, name)
					if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				socket := nativePaneServer(t, map[string]string{
					"w6:p3": "healthy", "w6:p4": "recycled", "w6:p5": "birthing",
				})
				values, err := config.ResolvePaths()
				if err != nil {
					t.Fatal(err)
				}
				ctx := context.Background()
				state := fleetdb.OpenSharedState(ctx, values)
				t.Cleanup(func() {
					if err := state.Close(); err != nil {
						t.Error(err)
					}
				})
				// "stopped" lived on a Herdr server that is gone, its supervisor with it.
				stopped := filepath.Join(testjail.ShortRoot(t), "stopped.sock")
				// Every row is written now, as spawn and the seat-host stamp it: "birthing" is inside its start window.
				written := time.Now().Unix()
				for _, item := range []struct {
					id, pane, socket string
					pid              int
				}{
					{"healthy", "w6:p3", socket, 20},
					{"dead", "w6:p4", socket, 30},
					{"stopped", "w1:p1", stopped, 40},
					// "birthing" is reserved, its supervisor not yet started under the pane shell.
					{"birthing", "w6:p5", socket, 0},
					// "ending" is ended: its end worker closed the pane, its supervisor still exiting.
					{"ending", "w6:p6", socket, 50},
				} {
					if err := state.PutSeat(ctx, fleetdb.Seat{
						SeatID: item.id, SessionID: item.id, Engine: "cc", Backend: "herdr", State: "live",
						Name: strings.ToUpper(item.id), HerdrSocket: item.socket, HerdrPane: item.pane,
						HerdrWorkspace: "w6", HerdrTerminalID: item.id, SeatHostPID: item.pid, SeatHostStart: 9,
						EndPending: item.id == "ending", UpdatedAt: written,
					}); err != nil {
						t.Fatal(err)
					}
				}
				db, err := store.Open()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := db.Close(); err != nil {
						t.Error(err)
					}
				})
				// Each dead seat's chat stays resumable from its transcript.
				for _, id := range []string{"dead", "stopped"} {
					seedNativeTranscript(ctx, t, db, values, id)
				}
				request := Request{View: compose.DefaultView, ReadOnly: readOnly}
				var result Result
				if cached {
					result, err = ScanCached(ctx, db, request)
				} else {
					result, err = Scan(ctx, db, request, &bytes.Buffer{})
				}
				if err != nil {
					t.Fatal(err)
				}
				if len(result.Errors) != 0 {
					t.Fatalf("dead seat failed the listing: %v", result.Errors)
				}
				got := map[string]compose.Row{}
				for _, row := range result.Output.Rows {
					if row.Backend == "herdr" {
						got[row.SeatID] = row
					}
				}
				healthy, dead := got["healthy"], got["dead"]
				if want := "HERDR DEAD stopped: Herdr socket " + stopped + " is gone and the seat's supervisor with it"; got["stopped"].Kind != compose.ResumeClaude ||
					got["stopped"].BackendError != want {
					t.Fatalf("seat of a stopped Herdr server = %+v, want resumable with %q", got["stopped"], want)
				}
				delete(got, "stopped")
				if len(got) != 2 || healthy.Kind != compose.LiveClaude || healthy.BackendError != "" ||
					healthy.CWD != testjail.Place("/jail/healthy") {
					t.Fatalf("healthy seat lost beside a dead one: %+v", got)
				}
				if dead.Kind != compose.ResumeClaude || !strings.Contains(dead.BackendError, "HERDR DEAD dead") ||
					dead.CWD != "" {
					t.Fatalf("dead seat presented as live or lost its diagnostic: %+v", dead)
				}
				// A writable listing retires the dead seat; a read-only one writes nothing.
				want := "live"
				if !readOnly {
					want = "lost"
				}
				stored, found, err := state.Seat(ctx, "dead")
				if err != nil || !found || stored.State != want || stored.HerdrPane != "w6:p4" {
					t.Fatalf("dead seat stored %+v (want state %s) found=%t err=%v", stored, want, found, err)
				}
			})
		}
	}
}

// seedNativeTranscript writes and indexes the Claude transcript of session id, recording no directory.
func seedNativeTranscript(ctx context.Context, t *testing.T, db *store.Store, values paths.Values, id string) {
	t.Helper()
	transcript := filepath.Join(values.Roots["cc"][0], id+".jsonl")
	body := "{\"type\":\"user\",\"message\":{\"content\":\"resume " + id + "\"}}\n"
	if err := os.WriteFile(transcript, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertTranscript(
		ctx,
		store.Transcript{UUID: id, Path: transcript, Size: int64(len(body)), PromptCount: 1},
	); err != nil {
		t.Fatal(err)
	}
}

// nativePaneServer answers pane.list with each pane (terminal and cwd named by
// its value) and pane.process_info with the shell pid 10 for any pane. A name
// opening with "OC | " is an OpenCode window's title too.
func nativePaneServer(t *testing.T, panes map[string]string) string {
	t.Helper()
	socket := filepath.Join(testjail.ShortRoot(t), "herdr.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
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
					Params struct {
						Pane string `json:"pane_id"`
					} `json:"params"`
				}
				if err := json.NewDecoder(conn).Decode(&req); err != nil {
					t.Errorf("decode herdr request: %v", err)
					return
				}
				result := map[string]any{
					"type":         "pane_process_info",
					"process_info": map[string]any{"pane_id": req.Params.Pane, "shell_pid": 10},
				}
				if req.Method == "pane.read" {
					result = map[string]any{"type": "pane_read", "read": map[string]any{
						"pane_id": req.Params.Pane, "text": "", "truncated": false,
					}}
				}
				if req.Method == "pane.list" {
					list := []any{}
					for pane, name := range panes {
						workspace, _, _ := strings.Cut(pane, ":")
						info := map[string]any{
							"pane_id":      pane,
							"workspace_id": workspace,
							"terminal_id":  name,
							"cwd":          testjail.Place("/jail/") + name,
						}
						if strings.HasPrefix(name, gather.OpenCodePaneTitlePrefix) {
							info["agent"], info["terminal_title"] = "opencode", name
							info["tab_id"], info["focused"] = workspace+":t1", false
						}
						list = append(list, info)
					}
					result = map[string]any{"type": "pane_list", "panes": list}
				}
				if err := json.NewEncoder(conn).
					Encode(map[string]any{"id": req.ID, "ok": true, "result": result}); err != nil {
					t.Errorf("reply herdr request: %v", err)
				}
			}()
		}
	}()
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
		<-done
	})
	return socket
}
