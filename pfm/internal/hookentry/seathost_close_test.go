package hookentry

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestSeatEngineEnded pins what an engine's end does to its seat: a reload
// awaited after a clean run restarts with the stored seat, anything else goes
// to closeSeat, a hangup keeping the seat for restoration.
func TestSeatEngineEnded(t *testing.T) {
	for _, tc := range []struct {
		name          string
		stored        bool
		reloadPending bool
		status        int
		faulted       bool
		wantReloading bool
		wantCode      int
		otherHost     bool
		wantStderr    string
		// leads plays a seat host leading its session; wantRetired a seat whose
		// row, recipe and reload record are gone while its pane stays.
		leads       bool
		wantRetired bool
		wantExec    []string
	}{
		{name: "reload after a clean run restarts", stored: true, reloadPending: true, wantReloading: true},
		{
			name: "reload after a faulted run closes", stored: true, reloadPending: true, status: 129, faulted: true,
			wantCode: 129,
		},
		{name: "hangup keeps the seat", stored: true, status: 129, wantCode: 129},
		{name: "absent seat ends with the engine's status", status: 7, wantCode: 7},
		{
			name: "another supervisor's seat stays", stored: true, status: 7, otherHost: true, wantCode: 1,
			wantStderr: "pfm internal seat-host: ended supervisor binding changed\n",
		},
		{name: "plain exit typed in a shell retires the seat and returns to it", stored: true, wantRetired: true},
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
			t.Chdir(root)
			previousLeads, previousShell, previousExec := seatHostLeadsSession, seatAccountShell, LaunchExec
			t.Cleanup(func() {
				seatHostLeadsSession, seatAccountShell, LaunchExec = previousLeads, previousShell, previousExec
			})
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
				HerdrSocket: "/fixture/owner.sock", HerdrPane: "w6:p3", ReloadPending: tc.reloadPending,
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
			next, reloading, code := seatEngineEnded(ctx, db, seat, tc.status, tc.faulted, &stderr,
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
			if reloading != tc.wantReloading || code != tc.wantCode || stderr.String() != tc.wantStderr ||
				found != (tc.stored && !tc.wantRetired) || (found && read != stored) || (tc.wantReloading && next != read) ||
				(!tc.wantReloading && next != seat) {
				t.Fatalf(
					"seatEngineEnded = %+v %t %d, stderr %q, stored %+v found=%t; want reloading %t code %d, stderr %q, seat %+v kept=%t",
					next,
					reloading,
					code,
					&stderr,
					read,
					found,
					tc.wantReloading,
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
