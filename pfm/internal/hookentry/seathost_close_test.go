package hookentry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestSeatEngineEnded pins what an engine's end does to its seat: it goes to
// closeSeat, a hangup keeping the seat for restoration, or to the user's shell.
func TestSeatEngineEnded(t *testing.T) {
	for _, tc := range []struct {
		name       string
		stored     bool
		status     int
		faulted    bool
		wantCode   int
		otherHost  bool
		wantStderr string
		// leads plays a seat host leading its session; wantRetired a seat whose
		// row, recipe and reload record are gone while its pane stays.
		leads       bool
		wantRetired bool
		wantExec    []string
		// wrapped plays a seat host whose parent, crosschat's Codex screen wrapper, leads the pane; wantLeft
		// is the program it leaves that wrapper.
		wrapped  bool
		wantLeft []string
	}{
		{name: "hangup keeps the seat", stored: true, status: 129, wantCode: 129},
		{name: "absent seat ends with the engine's status", status: 7, wantCode: 7},
		{
			name: "another supervisor's seat stays", stored: true, status: 7, otherHost: true, wantCode: 1,
			wantStderr: "pfm internal seat-host: ended supervisor binding changed\n",
		},
		{name: "plain exit typed in a shell retires the seat and returns to it", stored: true, wantRetired: true},
		{
			name: "plain exit under a screen wrapper leaves it the login shell", stored: true, wrapped: true,
			wantRetired: true, wantLeft: []string{"/fixture/bin/zsh", "-zsh"},
		},
		{
			name: "plain exit in the pane's own command becomes the login shell", stored: true, leads: true,
			wantRetired: true, wantCode: 1, wantExec: []string{"/fixture/bin/zsh", "-zsh"},
			wantStderr: "pfm internal seat-host: exec login shell /fixture/bin/zsh: exec refused by the fixture\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			values := paths.Values{StateDB: filepath.Join(root, "pfm.db"), SIDDir: filepath.Join(root, "sid")}
			configDir, cwd := filepath.Join(root, "claude"), filepath.Join(root, "work")
			for _, dir := range []string{values.SIDDir, configDir, cwd} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			reloadRecord := filepath.Join(values.SIDDir, paths.SIDReloadHerdrPrefix+"ended.pid")
			if err := os.WriteFile(reloadRecord, []byte("1\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(configDir, "history.jsonl"),
				[]byte(seatHistoryLine("/exit", "session")), 0o600); err != nil {
				t.Fatal(err)
			}
			fakeSeatCrosschat(t, func(chatrouter.FakeCall) chatrouter.FakeAnswer {
				return chatrouter.FakeAnswer{Exit: 4, Text: "crosschat: no chat session"}
			})
			t.Chdir(root)
			previousLeads, previousShell, previousExec := seatHostLeadsSession, seatAccountShell, LaunchExec
			previousParent := seatParentLeadsSession
			t.Cleanup(func() {
				seatHostLeadsSession, seatAccountShell, LaunchExec = previousLeads, previousShell, previousExec
				seatParentLeadsSession = previousParent
			})
			seatParentLeadsSession = func() bool { return tc.wrapped }
			left := ""
			if tc.wrapped {
				left = filepath.Join(root, "then.json")
			}
			t.Setenv(paths.EnvCrosschatScreenThen, left)
			seatHostLeadsSession = func() bool { return tc.leads }
			seatAccountShell = func(context.Context) (string, error) { return "/fixture/bin/zsh", nil }
			t.Setenv("PFM_AUTO_OPEN", "pfm")
			var execed []string
			var execDir string
			var execEnv []string
			LaunchExec = func(path string, argv, env []string) error {
				execed = append([]string{path}, argv...)
				execEnv = env
				dir, err := os.Getwd()
				if err != nil {
					t.Error(err)
				}
				execDir = dir
				return errors.New("exec refused by the fixture")
			}
			db := fleetdb.OpenSharedState(ctx, values)
			defer func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			}()
			seat := fleetdb.Seat{
				SeatID: "ended", SessionID: "session", Backend: "herdr", State: "live",
				HerdrSocket: "/fixture/owner.sock", HerdrPane: "w6:p3",
				SeatHostPID: 4242, SeatHostStart: 7, Engine: string(pfmengine.Claude),
			}
			stored := seat
			if tc.otherHost {
				stored.SeatHostPID = 4343
			}
			if tc.stored {
				if err := db.PutSeat(ctx, stored); err != nil {
					t.Fatal(err)
				}
				run := fleetdb.SeatRun{Binary: "claude", CWD: cwd}.WithEnvDelta(
					[]string{"CLAUDE_CONFIG_DIR=" + configDir}, nil)
				if err := db.WriteSeatRun(seat.SeatID, run); err != nil {
					t.Fatal(err)
				}
			}
			var stderr bytes.Buffer
			code := seatEngineEnded(ctx, db, seat, tc.status, tc.faulted, &stderr,
				config.Runtime{Paths: values})
			read, found, err := db.Seat(ctx, seat.SeatID)
			if err != nil {
				t.Fatal(err)
			}
			_, runErr := db.ReadSeatRun(seat.SeatID)
			_, recordErr := os.Stat(reloadRecord)
			retired := tc.stored && !found && errors.Is(runErr, fs.ErrNotExist) && errors.Is(recordErr, fs.ErrNotExist)
			if retired != tc.wantRetired || !slices.Equal(execed, tc.wantExec) {
				t.Fatalf("retired = %t (run %v, reload record %v), exec %q; want retired %t, exec %q",
					retired, runErr, recordErr, execed, tc.wantRetired, tc.wantExec)
			}
			if tc.wantExec != nil {
				wantEnv := []string{"SHELL=/fixture/bin/zsh", "PWD=" + cwd}
				if execDir != cwd || slices.Contains(execEnv, "PFM_AUTO_OPEN=pfm") ||
					!slices.Equal(execEnv[len(execEnv)-2:], wantEnv) {
					t.Fatalf(
						"login shell ran in %s with env tail %q (PFM_AUTO_OPEN kept %t); want %s, %q, cleared",
						execDir,
						execEnv[max(0, len(execEnv)-2):],
						slices.Contains(execEnv, "PFM_AUTO_OPEN=pfm"),
						cwd,
						wantEnv,
					)
				}
			}
			if tc.wantLeft != nil {
				raw, err := os.ReadFile(left)
				if err != nil {
					t.Fatal(err)
				}
				var then screenThen
				if err := json.Unmarshal(raw, &then); err != nil {
					t.Fatal(err)
				}
				wantEnv := []string{"SHELL=/fixture/bin/zsh", "PWD=" + cwd}
				kept := slices.ContainsFunc(then.Env, func(entry string) bool {
					return strings.HasPrefix(entry, "PFM_AUTO_OPEN=") ||
						strings.HasPrefix(entry, paths.EnvCrosschatScreenThen+"=")
				})
				if got := append([]string{then.Path}, then.Argv...); !slices.Equal(got, tc.wantLeft) ||
					then.Dir != cwd || kept || !slices.Equal(then.Env[len(then.Env)-2:], wantEnv) {
					t.Fatalf("left %q in %s, env tail %q (cleared names kept %t); want %q in %s, %q",
						got, then.Dir, then.Env[max(0, len(then.Env)-2):], kept, tc.wantLeft, cwd, wantEnv)
				}
			}
			if code != tc.wantCode || stderr.String() != tc.wantStderr ||
				found != (tc.stored && !tc.wantRetired) || (found && read != stored) {
				t.Fatalf(
					"seatEngineEnded = %d, stderr %q, stored %+v found=%t; want code %d, stderr %q, seat %+v kept=%t",
					code,
					&stderr,
					read,
					found,
					tc.wantCode,
					tc.wantStderr,
					stored,
					tc.stored,
				)
			}
		})
	}
}

// TestFailedSeatNoteKeepsTheRestoreNote: a failed start's note leads with its
// cause and keeps the note the seat held before (a restore's loss note), the
// same one across repeated failures; a start that succeeds keeps only that.
func TestFailedSeatNoteKeepsTheRestoreNote(t *testing.T) {
	restore := "your last message was not answered — re-send it"
	first := "the engine exited 1 after 300ms, inside its 10s start window: Error: fixture"
	for _, row := range []struct {
		name    string
		seat    fleetdb.Seat
		cause   string
		failed  string
		started string
	}{
		{
			name: "restored seat fails", seat: fleetdb.Seat{State: "lost", LostNote: restore}, cause: first,
			failed: first + " — before the failed start: " + restore, started: restore,
		},
		{
			name:  "failed seat fails again",
			seat:  fleetdb.Seat{State: "failed", LostNote: first + " — before the failed start: " + restore},
			cause: "open pane terminal: fixture", failed: "open pane terminal: fixture — before the failed start: " + restore,
			started: restore,
		},
		{
			name: "seat with no note fails", seat: fleetdb.Seat{State: "live"}, cause: first, failed: first,
		},
		{
			name: "failed seat with no kept note fails again", seat: fleetdb.Seat{State: "failed", LostNote: first},
			cause: "retry failed: fixture", failed: "retry failed: fixture",
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			failed := failedSeatNote(errors.New(row.cause), row.seat)
			if failed != row.failed {
				t.Fatalf("failedSeatNote = %q, want %q", failed, row.failed)
			}
			if started := startedSeatNote(failed); started != row.started {
				t.Fatalf("startedSeatNote(%q) = %q, want %q", failed, started, row.started)
			}
		})
	}
}
