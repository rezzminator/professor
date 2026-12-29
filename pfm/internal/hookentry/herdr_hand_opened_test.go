package hookentry

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// An OpenCode its user typed into a Herdr pane reports its own state there, under
// no seat and with no command that would bring it back as a chat of pfm's. One
// that is not the pane's foreground engine only inherited the pane, and is silent.
func TestHandOpenedOpenCodeReportsItsOwnPane(t *testing.T) {
	const (
		pane   = "w6:p3"
		report = `{"agent":"opencode","agent_session_id":"ses_a","pane_id":"w6:p3","source":"pfm","state":`
	)
	for _, tc := range []struct {
		name, event, stdin string
		front              string // the pane's foreground engine, "" a shell
		pid                int    // of the front engine: 900002 runs the hook
		stale              bool   // a seat pfm lost still names the pane
		noState            bool   // the host has no pfm state yet
		nested             bool   // the hook's OpenCode was started by the front one
		replay             bool   // a settle process replays the event
		want               []string
	}{
		{
			name: "working", event: "working", front: "opencode", pid: 900002,
			want: []string{`pane.report_agent ` + report + `"working"}`},
		},
		{
			name: "idle where an older seat was", event: "idle", front: "opencode", pid: 900002, stale: true,
			want: []string{`pane.report_agent ` + report + `"idle"}`},
		},
		{
			name: "before pfm keeps any state", event: "idle", front: "opencode", pid: 900002, noState: true,
			want: []string{`pane.report_agent ` + report + `"idle"}`},
		},
		{name: "a title", event: "title", stdin: `{"session_id":"ses_a","title":"Fix login"}`, front: "opencode", pid: 900002},
		{name: "run by a tool of the pane's Claude", event: "working", front: "claude", pid: 900002},
		{name: "beside another OpenCode in front", event: "working", front: "opencode", pid: 900044},
		{name: "behind a shell", event: "working"},
		{
			name: "run by an OpenCode the pane's one started", event: "working", front: "opencode", pid: 900002,
			nested: true,
		},
		{
			name: "replayed with no pfm state", event: "working", front: "opencode", pid: 900002,
			noState: true, replay: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idleProcessClock(t)
			server := newNativeReporterHerdr(t, "other-seat", pane, "native-terminal")
			if tc.front == "" {
				shellFrontNativeReporterPane(t, server, pane)
			} else {
				server.panes = append(server.panes, fakePane{
					id: pane, terminal: "native", pids: []int{tc.pid}, front: tc.front,
				})
			}
			root := t.TempDir()
			t.Setenv(paths.EnvHome, root)
			t.Setenv(paths.EnvStateDB, filepath.Join(root, "state.db"))
			t.Setenv("TMUX", "")
			if tc.front != "claude" {
				standOpenCodeAbove(t, tc.nested)
			}
			for key, value := range herdrPaneEnv(server, pane) {
				t.Setenv(key, value)
			}
			if !tc.noState {
				db := fleetdb.OpenSharedState(
					context.Background(),
					paths.Values{StateDB: filepath.Join(root, "state.db")},
				)
				defer func() { _ = db.Close() }()
				seat := fleetdb.Seat{SeatID: "other-seat", Backend: "tmux", State: "live", Engine: "cc"}
				if tc.stale {
					seat = fleetdb.Seat{
						SeatID: "lost-seat", Backend: "herdr", State: "live", Engine: "ox",
						HerdrSocket: server.path, HerdrPane: pane, HerdrTerminalID: "gone",
						SeatHostPID: 900050, SeatHostStart: 1, SeatHostBirth: 1,
					}
				}
				if err := db.PutSeat(context.Background(), seat); err != nil {
					t.Fatal(err)
				}
			}
			stdin := tc.stdin
			if stdin == "" {
				stdin = `{"session_id":"ses_a"}`
			}
			var stderr bytes.Buffer
			var rc int
			if tc.replay {
				rc = settleHerdrStateWithWait([]string{
					herdrSettleSeat,
					"7",
					`{"state":"idle"}`,
					stdin,
					"lost-seat",
					"ses_a",
					"--engine",
					"opencode",
					tc.event,
				}, &stderr, testHerdrDeps(), func() { t.Fatal("a replay with no seat waited") })
			} else {
				rc = reportToHerdr(
					[]string{"--engine", "opencode", tc.event}, strings.NewReader(stdin), &stderr, testHerdrDeps(),
				)
			}
			if rc != 0 || stderr.Len() != 0 {
				t.Fatalf("rc=%d stderr=%s", rc, &stderr)
			}
			if got := server.calls(); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Herdr calls:\n got %q\nwant %q", got, tc.want)
			}
		})
	}
}

// standOpenCodeAbove makes the fixture's process 900002 the OpenCode that ran the
// hook, or, nested, the one that started another OpenCode which ran it.
func standOpenCodeAbove(t *testing.T, nested bool) {
	t.Helper()
	proc := os.Getenv(paths.EnvProcRoot)
	read := func(pid int) string {
		body, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "stat"))
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	write := func(pid int, name, body string) {
		dir := filepath.Join(proc, strconv.Itoa(pid))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(900002, "cmdline", "opencode\x00")
	if nested {
		write(900003, "cmdline", "opencode\x00")
		write(900003, "stat", strings.Replace(read(900002), "900002 (pfm) S 900001", "900003 (pfm) S 900002", 1))
		write(os.Getpid(), "stat", strings.Replace(read(os.Getpid()), " S 900002", " S 900003", 1))
	}
}
