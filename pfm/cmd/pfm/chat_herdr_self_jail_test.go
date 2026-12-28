//go:build jail

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
)

// An unnamed native Herdr seat finds itself: whoami prints a handle that
// status resolves.
func TestUnnamedHerdrSeatFindsItself(t *testing.T) {
	jailTest(t)
	values := jailPaths(t)
	socket := filepath.Join(t.TempDir(), "h.sock")
	serveNativeAdapter(t, socket, map[string]string{
		"pane.get":  `{"type":"pane_info","pane":{"pane_id":"w6:p3","workspace_id":"w6","terminal_id":"fixture-w6:p3","tab_id":"w6:t1","focused":true}}`,
		"pane.list": `{"type":"pane_list","panes":[{"pane_id":"w6:p3","workspace_id":"w6","terminal_id":"fixture-w6:p3","tab_id":"w6:t1","focused":true}]}`,
		"agent.get": `{"type":"agent_info","agent":{"pane_id":"w6:p3","terminal_id":"fixture-w6:p3","workspace_id":"w6","tab_id":"w6:t1","focused":true,"agent":"claude","agent_status":"idle","state_change_seq":0,"revision":1}}`,
		"pane.process_info": fmt.Sprintf(
			`{"type":"pane_process_info","process_info":{"pane_id":"w6:p3","shell_pid":900001,"foreground_processes":[{"pid":%d,"argv0":"claude"}]}}`,
			os.Getpid(),
		),
		"pane.read": `{"type":"pane_read","read":{"pane_id":"p3","workspace_id":"w6","text":"❯ \n","truncated":false}}`,
	})
	seat := fleetdb.Seat{
		SeatID: "native-unnamed", SessionID: "native-session", Engine: "cc", Backend: "herdr", State: "live",
		HerdrSocket: socket, HerdrPane: "w6:p3", HerdrWorkspace: "w6", HerdrTerminalID: "fixture-w6:p3",
	}
	values.ProcRoot = t.TempDir()
	t.Setenv(paths.EnvProcRoot, values.ProcRoot)
	stageNativeCallerProc(t, values.ProcRoot, seat.SeatID)
	if err := gather.StampHerdrHost(gather.NewProcFS(values.ProcRoot), &seat, 900001); err != nil {
		t.Fatal(err)
	}
	state := fleetdb.OpenSharedState(context.Background(), values)
	if err := state.PutSeat(context.Background(), seat); err != nil {
		t.Fatal(err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("HERDR_SOCKET_PATH", socket)
	t.Setenv("HERDR_PANE_ID", "w6:p3")
	handle := resolve.SeatPrefix + seat.SeatID
	serveCrosschat(t, func(chatrouter.FakeCall) chatrouter.FakeAnswer {
		return chatrouter.FakeAnswer{JSON: map[string]any{
			"name": handle, "address": handle, "session_id": seat.SessionID, "engine": "claude", "state": "idle",
			"terminal": "herdr:" + socket + ":fixture-w6:p3",
		}}
	})

	var stdout, stderr bytes.Buffer
	if code := run([]string{"chat", "whoami"}, &stdout, &stderr); code != 0 ||
		strings.TrimSpace(stdout.String()) != handle {
		t.Fatalf("whoami code=%d stdout=%q stderr=%q, want %q", code, stdout.String(), stderr.String(), handle)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"chat", "status", handle}, &stdout, &stderr); code != 0 {
		t.Fatalf("status %s code=%d stdout=%q stderr=%q", handle, code, stdout.String(), stderr.String())
	}
}

// stageNativeCallerProc writes a jailed /proc in which this test process runs
// under seatID's seat host (pid 900001), the ancestry the Herdr caller proof
// demands of a native seat's own process.
func stageNativeCallerProc(t *testing.T, root, seatID string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "stat"), []byte("btime 1000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []struct {
		pid, parent int
		argv        string
	}{
		{900001, 1, "/fixture/pfm\x00internal\x00seat-host\x00" + seatID + "\x00"},
		{os.Getpid(), 900001, "pfm-test\x00"},
	} {
		dir := filepath.Join(root, strconv.Itoa(entry.pid))
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		fields := make([]string, 24)
		for i := range fields {
			fields[i] = "0"
		}
		fields[0], fields[1], fields[19] = "S", strconv.Itoa(entry.parent), "100"
		if err := os.WriteFile(
			filepath.Join(dir, "stat"),
			[]byte(fmt.Sprintf("%d (pfm) %s", entry.pid, strings.Join(fields, " "))),
			0o600,
		); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(entry.argv), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
