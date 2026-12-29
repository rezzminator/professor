package exitclose

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestCloses: a kill record closes any engine's terminal; a Claude session's
// `/exit d` closes it; a plain /exit, an unread history and another engine's
// clean end keep the shell.
func TestCloses(t *testing.T) {
	const session = "d1039c44-3ec0-4979-98a0-6ee155e39071"
	for _, tc := range []struct {
		name    string
		engine  pfmengine.ID
		killed  bool
		history string
		since   time.Time
		want    bool
		warns   int
	}{
		{name: "killed claude closes", engine: pfmengine.Claude, killed: true, history: historyLine("/exit", session), want: true},
		{name: "killed codex closes", engine: pfmengine.Codex, killed: true, want: true},
		{name: "claude exit d closes", engine: pfmengine.Claude, history: historyLine("/exit d", session), want: true},
		{name: "claude plain exit keeps the shell", engine: pfmengine.Claude, history: historyLine("/exit", session)},
		{name: "claude without history keeps the shell", engine: pfmengine.Claude, warns: 1},
		{
			name: "claude that typed nothing keeps the shell in silence", engine: pfmengine.Claude,
			history: historyLine("/exit d", "another-session"),
		},
		{
			name: "claude exit d of an earlier run keeps the shell", engine: pfmengine.Claude,
			history: historyLine("/exit d", session), since: time.UnixMilli(1796324028551),
		},
		{
			name: "killed claude closes whatever its run typed", engine: pfmengine.Claude, killed: true,
			history: historyLine("/exit", session), since: time.UnixMilli(1796324028551), want: true,
		},
		{name: "codex reads no history", engine: pfmengine.Codex, history: historyLine("/exit d", session)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, recorder := obs.Test(t)
			ctx := context.Background()
			root := t.TempDir()
			state := fleetdb.OpenSharedState(ctx, paths.Values{StateDB: filepath.Join(root, "pfm.db")})
			defer func() {
				if err := state.Close(); err != nil {
					t.Error(err)
				}
			}()
			if tc.killed {
				if err := state.Kill(ctx, session, 1); err != nil {
					t.Fatal(err)
				}
			}
			if tc.history != "" {
				if err := os.WriteFile(filepath.Join(root, historyFile), []byte(tc.history), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := Closes(ctx, state, tc.engine, root, session, tc.since); got != tc.want {
				t.Fatalf("Closes(%s, %s) = %t, want %t", tc.engine, root, got, tc.want)
			}
			warned := 0
			for _, record := range recorder.Records() {
				if record.Level == "WARN" {
					warned++
				}
			}
			if warned != tc.warns {
				t.Fatalf("warned %d times, want %d: %s", warned, tc.warns, recorder.Raw())
			}
		})
	}
}

// TestTerminalCloses: only CloseStatus closes; a clean exit, a failure and a
// hangup keep the shell.
func TestTerminalCloses(t *testing.T) {
	for status, want := range map[int]bool{75: true, 0: false, 1: false, 74: false, 76: false, 129: false} {
		if got := TerminalCloses(status); got != want {
			t.Errorf("TerminalCloses(%d) = %t, want %t", status, got, want)
		}
	}
}

// TestTerminalVerb: the shim's question answers 0 only for CloseStatus, 1
// for every other status, 2 when it is asked wrongly.
func TestTerminalVerb(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want int
	}{
		{args: []string{"--status", "75"}, want: 0},
		{args: []string{"--status", "0"}, want: 1},
		{args: []string{"--status", "1"}, want: 1},
		{args: []string{"--status", "130"}, want: 1},
		{args: []string{"--status", "255"}, want: 1},
		{args: []string{"--status", "256"}, want: 2},
		{args: []string{"--status", "-1"}, want: 2},
		{args: []string{"--status", "x"}, want: 2},
		{args: []string{}, want: 2},
		{args: []string{"--status", "75", "extra"}, want: 2},
	} {
		var stderr bytes.Buffer
		if got := TerminalVerb(tc.args, &stderr); got != tc.want {
			t.Errorf("TerminalVerb(%q) = %d, want %d; stderr %q", tc.args, got, tc.want, &stderr)
		}
	}
}

// TestTmuxClose pins both spellings of the close: the hook's argv and the
// command string a kill's if-shell runs; the kill package's tmux close jail test runs both.
func TestTmuxClose(t *testing.T) {
	wantArgs := []string{
		"set-option", "-t", "%3", "destroy-unattached", "off", ";",
		"if-shell", "-F", "-t", "%3", "#{session_attached}", "detach-client -s %3 -E 'exit 75'",
	}
	if got := TmuxCloseArgs("%3"); !slices.Equal(got, wantArgs) {
		t.Fatalf("TmuxCloseArgs = %q, want %q", got, wantArgs)
	}
	want := `if-shell -F -t %3 '#{session_attached}' "detach-client -s %3 -E 'exit 75'"`
	if got := TmuxCloseCommand("%3"); got != want {
		t.Fatalf("TmuxCloseCommand = %q, want %q", got, want)
	}
}
