package hookentry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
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
)

// seatEndKeepsShell reports whether ended's engine end leaves its pane to the
// user's shell: a clean exit with no end pending whose chat was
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
	if ended.EndPending || status != 0 || faulted {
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
	retired := retireEndedSeat(ctx, db, host, ended, stderr, runtime)
	if !retired {
		return 0, false
	}
	if seatHostLeadsSession() {
		return seatLoginShell(ctx, cwd, stderr), true
	}
	if file := (paths.OSEnv{}).Get(paths.EnvCrosschatScreenThen); file != "" && seatParentLeadsSession() {
		leaveLoginShell(ctx, file, cwd, stderr)
	}
	return 0, true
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
var seatShellCleared = []string{
	paths.EnvSeatHostEnd,
	paths.EnvCrosschatScreenThen,
	"PFM_AUTO_OPEN",
	"CC_AUTO_OPEN",
	"VSCODE_AUTO_CC",
	"PWD",
	"SHELL",
}

// seatParentLeadsSession reports whether the seat host's parent leads its session: crosschat's Codex screen
// wrapper as a pane's own command; a seam so a test can play either.
var seatParentLeadsSession = func() bool {
	sid, err := unix.Getsid(0)
	return err == nil && sid == os.Getppid()
}

// seatLoginShell replaces the seat host with the account's login shell in cwd;
// it returns only when the exec failed.
func seatLoginShell(ctx context.Context, cwd string, stderr io.Writer) int {
	shell := loginShellIn(ctx, cwd, stderr)
	err := LaunchExec(shell.Path, shell.Argv, shell.Env)
	fmt.Fprintf(stderr, "pfm internal seat-host: exec login shell %s: %v\n", shell.Path, err)
	return 1
}

// screenThen is the program crosschat's Codex screen wrapper gives its terminal to after the screen
// (crosschat's CROSSCHAT_SCREEN_THEN file).
type screenThen struct {
	Path string   `json:"path"`
	Argv []string `json:"argv"`
	Env  []string `json:"env"`
	Dir  string   `json:"dir"`
}

// leaveLoginShell leaves in file the login shell the wrapper above the seat host becomes: it, not the seat
// host, is the pane's own command, so the pane would end with it.
func leaveLoginShell(ctx context.Context, file, cwd string, stderr io.Writer) {
	raw, err := json.Marshal(loginShellIn(ctx, cwd, stderr))
	if err == nil {
		err = atomicfile.Write(file, raw, 0o600)
	}
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal seat-host: leave the login shell for this pane: %v\n", err)
	}
}

// loginShellIn is the account's login shell (SHELL, then /bin/sh, when the lookup fails) in cwd, the chat's
// folder, which it enters (the shell stays where it is when cwd is gone).
func loginShellIn(ctx context.Context, cwd string, stderr io.Writer) screenThen {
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
	dir := ""
	if cwd != "" {
		if err := os.Chdir(cwd); err != nil {
			fmt.Fprintf(stderr, "pfm internal seat-host: open the shell in %s: %v\n", cwd, err)
		} else {
			set, dir = append(set, "PWD="+cwd), cwd
		}
	}
	return screenThen{
		Path: shell, Argv: []string{"-" + filepath.Base(shell)},
		Env: seatEnvironment(os.Environ(), set, seatShellCleared), Dir: dir,
	}
}
