package hookentry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/exitclose"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/loginshell"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// seatEndKeepsShell reports whether ended's engine end leaves its pane to the
// user's shell: a clean exit with no end or reload pending whose chat was
// neither killed nor ended by `/exit d` or `/exit e` (exitclose.Closes, which
// reads the history of the config dir the engine ran with, from the
// supervisor's birth on: an earlier run's prompt was typed under another
// supervisor). run is the seat's recipe, its zero value when unread.
func seatEndKeepsShell(
	ctx context.Context,
	db *fleetdb.Store,
	ended fleetdb.Seat,
	status int,
	faulted bool,
	stderr io.Writer,
	home string,
) (run fleetdb.SeatRun, keep bool) {
	if ended.EndPending || ended.ReloadPending || status != 0 || faulted {
		return run, false
	}
	env := os.Environ()
	run, err := db.ReadSeatRun(ended.SeatID)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal seat-host: read ended seat %s recipe, judging its exit by this "+
			"supervisor's environment: %v\n", ended.SeatID, err)
	} else {
		env = run.Environ(env)
	}
	configDir := claudeplugin.ConfigDirIn(&paths.MapEnv{Values: map[string]string{
		storeGuardEnv: claudelaunch.ConfigDirFromEnv(env),
	}}, home)
	var since time.Time
	if ended.SeatHostBirth > 0 {
		since = time.Unix(ended.SeatHostBirth, 0)
	}
	return run, !exitclose.Closes(ctx, db, pfmengine.ID(ended.Engine), configDir, ended.SessionID, since)
}

// seatShell retires ended, the seat host's own seat, as an end does but
// leaves its pane open: a seat host leading its session (the pane's own
// command) becomes the account's login shell in cwd, the chat's folder; one a
// typed harness started returns 0 to the shell that typed it. kept is false
// when the seat is no longer this supervisor's to retire, or retiring it
// failed: closeSeat decides then.
func seatShell(
	ctx context.Context,
	db *fleetdb.Store,
	host, ended fleetdb.Seat,
	cwd string,
	stderr io.Writer,
	runtime config.Runtime,
) (code int, kept bool) {
	unlock, err := fleetdb.LockSeat(ctx, runtime.Paths, fleetdb.ConversationIdentity(ended.SessionID, ended.SeatID))
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal seat-host: lock ended seat %s: %v\n", ended.SeatID, err)
		return 0, false
	}
	retired := false
	current, found, err := db.Seat(ctx, ended.SeatID)
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "pfm internal seat-host: read ended seat: %v\n", err)
	case !found || current.EndPending || current.ReloadPending || !sameSeatHost(current, host):
	default:
		if err := spawn.RetireHerdrSeatRecords(ctx, db, runtime.Paths.SIDDir, current.SeatID); err != nil {
			fmt.Fprintf(stderr, "pfm internal seat-host: retire ended seat %s: %v\n", current.SeatID, err)
		} else {
			retired = true
		}
	}
	if err := unlock(); err != nil {
		fmt.Fprintf(stderr, "pfm internal seat-host: unlock ended seat %s: %v\n", ended.SeatID, err)
	}
	if !retired {
		return 0, false
	}
	if !seatHostLeadsSession() {
		return 0, true
	}
	return seatLoginShell(ctx, cwd, stderr), true
}

// seatHostLeadsSession reports whether the seat host leads its own session,
// as a pane's own command does; a seam so a test can play either.
var seatHostLeadsSession = func() bool {
	sid, err := unix.Getsid(0)
	return err == nil && sid == os.Getpid()
}

// seatAccountShell is the account's login shell (loginshell.Lookup), bounded
// so a hung directory service never holds the pane; a seam so a test names
// the shell.
var seatAccountShell = func(ctx context.Context) (string, error) {
	ctx, cancel := clock.WithTimeout(ctx, clock.Real, 5*time.Second)
	defer cancel()
	return loginshell.Lookup(ctx, obs.Runner(deps.RealRunner{}), os.Getuid())
}

// seatShellCleared are the variables the seat host's environment carries that
// the user's shell must not: the ended engine's status, and the first-prompt
// request that would open the picker over the shell the user returned to.
var seatShellCleared = []string{paths.EnvSeatHostEnd, "PFM_AUTO_OPEN", "CC_AUTO_OPEN", "VSCODE_AUTO_CC", "PWD", "SHELL"}

// seatLoginShell replaces the seat host with the account's login shell (SHELL,
// then /bin/sh, when the lookup fails) in cwd, the chat's folder (where it
// stays when cwd is gone); it returns only when the exec failed.
func seatLoginShell(ctx context.Context, cwd string, stderr io.Writer) int {
	shell, err := seatAccountShell(ctx)
	if err == nil && shell == "" {
		err = errors.New("the account has no login shell")
	}
	if err != nil {
		shell = paths.OSEnv{}.Get("SHELL")
		if shell == "" {
			shell = "/bin/sh"
		}
		fmt.Fprintf(stderr, "pfm internal seat-host: login shell lookup: %v; using %s\n", err, shell)
	}
	set := []string{"SHELL=" + shell}
	if cwd != "" {
		if err := os.Chdir(cwd); err != nil {
			fmt.Fprintf(stderr, "pfm internal seat-host: open the shell in %s: %v\n", cwd, err)
		} else {
			set = append(set, "PWD="+cwd)
		}
	}
	env := seatEnvironment(os.Environ(), set, seatShellCleared)
	err = LaunchExec(shell, []string{"-" + filepath.Base(shell)}, env)
	fmt.Fprintf(stderr, "pfm internal seat-host: exec login shell %s: %v\n", shell, err)
	return 1
}
