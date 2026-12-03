package hookentry

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	"github.com/rezzminator/professor/pfm/internal/exitclose"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/reload"
)

// tmuxExitClose closes the terminals a tmux chat is attached from when its
// engine's end is a full close (exitclose.Closes, reading the history typed
// since the chat's tmux session was created): every client of the chat's
// session detaches into `exit CloseStatus`, so the shell that ran the attach
// exits on it (the shim's _pfm_own_terminal). Any other end leaves the
// clients to tmux: the session ends with its engine and each attach returns 0
// to the shell that ran it. A /clear or resume end, a reload's own /exit and
// an end while a reload awaits its seat end no chat (tmuxSeatLifecycle).
func (reporter *herdrReporter) tmuxExitClose(ctx context.Context, payload herdrPayload) (returnErr error) {
	identity := reporter.deps.identity()
	pane, socket := identity.TMUXPane, identity.TmuxSocket()
	if reporter.options.event != herdr.EventEnd || payload.SessionID == "" || pane == "" ||
		payload.Reason == herdrReasonClear || payload.Reason == herdrReasonResume {
		return nil
	}
	inFlight, err := reload.ExitTyped(reporter.deps.sidDir, filepath.Base(socket), pane)
	if err != nil {
		return fmt.Errorf("read the reload of tmux pane %s: %w", pane, err)
	}
	if inFlight {
		return nil
	}
	db := fleetdb.OpenSharedState(ctx, *reporter.deps.seatPaths)
	defer func() {
		if err := db.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close exit-close state: %w", err))
		}
	}()
	seat, found, err := db.Seat(ctx, filepath.Base(socket))
	if err != nil {
		return fmt.Errorf("read the tmux seat of pane %s: %w", pane, err)
	}
	if found && seat.ReloadPending {
		return nil
	}
	created, err := reporter.deps.tmux(ctx, socket, "display-message", "-p", "-t", pane, "#{session_created}")
	if err != nil {
		return fmt.Errorf("read the session start of tmux pane %s: %w", pane, err)
	}
	seconds, err := strconv.ParseInt(strings.TrimSpace(created), 10, 64)
	if err != nil || seconds <= 0 {
		return fmt.Errorf("read the session start of tmux pane %s: %q is no Unix time: %w", pane, created, err)
	}
	env := &paths.MapEnv{Values: map[string]string{storeGuardEnv: reporter.deps.getenv(storeGuardEnv)}}
	configDir := claudeplugin.ConfigDirIn(env, reporter.deps.seatPaths.Home)
	if !exitclose.Closes(ctx, db, reporter.options.engine, configDir, payload.SessionID, time.Unix(seconds, 0)) {
		return nil
	}
	if _, err := reporter.deps.tmux(ctx, socket, exitclose.TmuxCloseArgs(pane)...); err != nil {
		return fmt.Errorf("close the terminals attached to tmux pane %s: %w", pane, err)
	}
	return nil
}
