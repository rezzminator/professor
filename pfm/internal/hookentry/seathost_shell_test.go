package hookentry

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/exitclose"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestSeatEndKeepsShell pins which ended engines leave their pane to the
// user's shell: a clean end with nothing pending whose chat was not killed and
// whose last prompt in its own config dir's history is no `/exit d|e` typed
// since its supervisor's birth.
func TestSeatEndKeepsShell(t *testing.T) {
	for _, tc := range []struct {
		name       string
		history    string
		killed     bool
		pending    string
		status     int
		faulted    bool
		noRecipe   bool
		birth      int64
		want       bool
		wantStderr string
	}{
		{name: "plain exit keeps the shell", history: "/exit", want: true},
		{name: "exit d closes", history: "/exit d"},
		{name: "exit e closes", history: "/exit e"},
		{name: "an earlier supervisor's exit d keeps the shell", history: "/exit d", birth: 1796324029, want: true},
		{name: "exit d in the supervisor's first second closes", history: "/exit d", birth: 1796324028},
		{name: "a killed chat closes", history: "/exit", killed: true},
		{name: "a pending end closes", history: "/exit", pending: "end"},
		{name: "a failed engine closes", history: "/exit", status: 1},
		{name: "an engine that asks for a full close gets it", history: "/exit", status: exitclose.CloseStatus},
		{name: "a faulted run closes", history: "/exit", faulted: true},
		{
			name: "an unread recipe reads the supervisor's own config dir", history: "/exit d", noRecipe: true,
			wantStderr: "pfm internal seat-host: read ended seat ended recipe, judging its exit by this supervisor's " +
				"environment: ",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			db := fleetdb.OpenSharedState(ctx, paths.Values{StateDB: filepath.Join(root, "pfm.db")})
			defer func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			}()
			configDir := filepath.Join(root, "claude")
			if err := os.MkdirAll(configDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(configDir, "history.jsonl"),
				[]byte(seatHistoryLine(tc.history, "session")), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(root, "elsewhere"))
			if tc.noRecipe {
				t.Setenv("CLAUDE_CONFIG_DIR", configDir)
			} else {
				run := fleetdb.SeatRun{Binary: "claude", CWD: root}.WithEnvDelta(
					[]string{"CLAUDE_CONFIG_DIR=" + configDir}, nil)
				if err := db.WriteSeatRun("ended", run); err != nil {
					t.Fatal(err)
				}
			}
			if tc.killed {
				if err := db.Kill(ctx, "session", 1); err != nil {
					t.Fatal(err)
				}
			}
			ended := fleetdb.Seat{
				SeatID: "ended", SessionID: "session", Engine: string(pfmengine.Claude),
				EndPending: tc.pending == "end", SeatHostBirth: tc.birth,
			}
			var stderr bytes.Buffer
			_, got := seatEndKeepsShell(ctx, db, ended, tc.status, tc.faulted, &stderr, root)
			said, _, _ := strings.Cut(stderr.String(), "environment: ")
			if tc.wantStderr != "" {
				said += "environment: "
			}
			if got != tc.want || said != tc.wantStderr {
				t.Fatalf(
					"seatEndKeepsShell = %t, stderr %q; want %t, stderr starting %q",
					got,
					&stderr,
					tc.want,
					tc.wantStderr,
				)
			}
		})
	}
}

// seatHistoryLine is the line Claude Code appends to history.jsonl for a
// prompt typed in session.
func seatHistoryLine(display, session string) string {
	return `{"display":"` + display + `","pastedContents":{},"timestamp":1796324028550,"project":"/work",` +
		`"sessionId":"` + session + `"}` + "\n"
}
