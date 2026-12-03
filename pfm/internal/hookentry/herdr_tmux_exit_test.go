package hookentry

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/exitclose"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestHerdrTmuxExitClose pins which session ends close the terminals a tmux
// chat is attached from, on the chat's own server: a kill, or `/exit d|e`
// typed since the session was created in the chat's own config dir's history;
// a plain /exit, an earlier run's `/exit d`, a /clear, a reload's own /exit
// and an end while a reload awaits the seat close none.
func TestHerdrTmuxExitClose(t *testing.T) {
	for _, tc := range []struct {
		name    string
		engine  pfmengine.ID
		event   herdr.Event
		reason  string
		history string
		killed  bool
		reload  bool
		pending bool
		created string
		// readsStart: the end reaches the history question, so tmux is asked the session's start.
		readsStart bool
		want       bool
	}{
		{name: "exit d closes", engine: pfmengine.Claude, history: "/exit d", want: true},
		{name: "exit e closes", engine: pfmengine.Claude, history: "/exit e", want: true},
		{name: "plain exit keeps the shell", engine: pfmengine.Claude, history: "/exit", readsStart: true},
		{name: "a killed codex chat closes", engine: pfmengine.Codex, killed: true, want: true},
		{name: "a clear ends no chat", engine: pfmengine.Claude, reason: herdrReasonClear, history: "/exit d"},
		{name: "a reload's own exit ends no chat", engine: pfmengine.Claude, killed: true, reload: true},
		{name: "a start closes nothing", engine: pfmengine.Claude, event: herdr.EventStart, history: "/exit d"},
		{name: "an end while a reload awaits closes nothing", engine: pfmengine.Claude, history: "/exit d", pending: true},
		{
			name: "an earlier run's exit d keeps the shell", engine: pfmengine.Claude, history: "/exit d",
			created: "1796324029", readsStart: true,
		},
		{
			name: "exit d in the session's first second closes", engine: pfmengine.Claude, history: "/exit d",
			created: "1796324028", want: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			values := paths.Values{Home: root, StateDB: filepath.Join(root, "pfm.db")}
			configDir := filepath.Join(root, "claude")
			if err := os.MkdirAll(configDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(configDir, "history.jsonl"),
				[]byte(seatHistoryLine(tc.history, "session")), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.killed {
				db := fleetdb.OpenSharedState(ctx, values)
				if err := db.Kill(ctx, "session", 1); err != nil {
					t.Fatal(err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			socket := filepath.Join(root, "cc-exit")
			if tc.pending {
				db := fleetdb.OpenSharedState(ctx, values)
				seat := fleetdb.Seat{
					SeatID: "cc-exit", SessionID: "session", Engine: "cc", Backend: "tmux",
					State: "live", ReloadPending: true,
				}
				if err := db.PutSeat(ctx, seat); err != nil {
					t.Fatal(err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			created := tc.created
			if created == "" {
				created = "1796324000"
			}
			if tc.reload {
				holdReload(t, root, "cc-exit", "%0", true)
			}
			event := tc.event
			if event == "" {
				event = herdr.EventEnd
			}
			env := map[string]string{
				"TMUX": socket + ",12,0", "TMUX_PANE": "%0", "CLAUDE_CONFIG_DIR": configDir,
			}
			var calls [][]string
			reporter := herdrReporter{
				options: herdrOptions{engine: tc.engine, event: event},
				deps: herdrDeps{
					seatPaths: &values, sidDir: root,
					getenv: func(key string) string { return env[key] },
					tmux: func(_ context.Context, socket string, args ...string) (string, error) {
						calls = append(calls, append([]string{socket}, args...))
						if len(args) != 0 && args[0] == "display-message" {
							return created + "\n", nil
						}
						return "", nil
					},
				},
			}
			err := reporter.tmuxExitClose(ctx, herdrPayload{SessionID: "session", Reason: tc.reason})
			var want [][]string
			if tc.readsStart || tc.want {
				want = [][]string{{socket, "display-message", "-p", "-t", "%0", "#{session_created}"}}
			}
			if tc.want {
				want = append(want, append([]string{socket}, exitclose.TmuxCloseArgs("%0")...))
			}
			if err != nil || !slices.EqualFunc(calls, want, slices.Equal) {
				t.Fatalf("tmuxExitClose = %v, tmux calls %q; want nil, %q", err, calls, want)
			}
		})
	}
}
