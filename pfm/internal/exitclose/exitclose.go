// Package exitclose decides what a chat's end does to the terminal it ran in:
// a full close (the pane or terminal goes, as a kill takes it) or the user's
// own shell. A clean end keeps the shell unless the chat was killed or its
// user typed `/exit d` or `/exit e`; Claude Code's prompt history is the only
// record of the latter, since the transcript no longer carries /exit.
//
// Entry points:
//   - Closes: the decision for one ended session.
//   - ClearCloses: whether a /clear was typed as `/clear d` or `/clear e`,
//     which ends the chat with a full close instead.
//   - CloseStatus, TerminalCloses: the exit status a terminal's harness returns
//     on a full close, and whether a status is one.
//   - TerminalVerb: `pfm internal exit-close --status N`, the shim asking it.
//   - TmuxCloseArgs, TmuxCloseCommand: the tmux close handing every client
//     attached to a chat's session CloseStatus, as argv and as a command string.
//
// history.go reads the last prompt a session typed from the tail of Claude
// Code's history.jsonl.
package exitclose

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/rezzminator/professor/pfm/internal/cli"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// CloseStatus is the exit status of a terminal's harness whose chat ended in
// a full close: the shell that ran it exits on it (the shim's
// _pfm_own_terminal), every other status hands that shell its prompt back.
// 75 is EX_TEMPFAIL, a status no engine or tmux client returns on its own. omp
// returns it for `/exit d` and `/exit e` (the professor plugin's omp/ui.ts).
const CloseStatus = 75

// TerminalCloses reports whether a harness's exit status asks the terminal
// that ran it to close.
func TerminalCloses(status int) bool {
	return status == CloseStatus
}

// TerminalVerb is `pfm internal exit-close --status N`: the shim's
// _pfm_own_terminal asking whether a harness that exited N closes the terminal
// it owns. It exits 0 for a full close, 1 for any other status (the shell
// stays), 2 on a usage error.
func TerminalVerb(args []string, stderr io.Writer) int {
	flags := cli.NewFlagSet("internal exit-close", "usage: pfm internal exit-close --status N", stderr)
	status := flags.Int("status", -1, "the exit status of the harness the terminal ran")
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if *status < 0 || *status > 255 || flags.NArg() != 0 {
		fmt.Fprintln(stderr, "pfm internal exit-close: want --status N, an exit status 0-255, and nothing else")
		return 2
	}
	if TerminalCloses(*status) {
		return 0
	}
	return 1
}

// tmuxAttached is the tmux format true while a client is attached to the
// target's session: detach-client refuses a session with none, which would
// abort the command list it runs in.
const tmuxAttached = "#{session_attached}"

// tmuxDetach is the tmux command that detaches every client of pane's session
// by replacing each with `exit CloseStatus`, so the `tmux attach` a shell ran
// returns CloseStatus to it.
func tmuxDetach(pane string) string {
	return "detach-client -s " + pane + " -E 'exit " + strconv.Itoa(CloseStatus) + "'"
}

// TmuxCloseArgs is the tmux argv, run on the chat's own server, that closes
// the terminals attached to pane's session while its engine ends: every
// client detaches into `exit CloseStatus`, none attached is no error. A
// launcher's nested attach sets destroy-unattached, which would kill the
// session, and the engine still ending in it, as its last client leaves: it
// goes off first.
func TmuxCloseArgs(pane string) []string {
	return []string{
		"set-option", "-t", pane, "destroy-unattached", "off", ";",
		"if-shell", "-F", "-t", pane, tmuxAttached, tmuxDetach(pane),
	}
}

// TmuxCloseCommand is the same close as one tmux command string, for a
// command list another tmux command runs (a kill's `if-shell … kill-server`).
func TmuxCloseCommand(pane string) string {
	return "if-shell -F -t " + pane + " '" + tmuxAttached + "' \"" + tmuxDetach(pane) + "\""
}

// Closes reports whether sessionID's clean end is a full close: a kill record
// names it, or, for a Claude session, its last typed prompt is `/exit d` or
// `/exit e` in configDir's history, typed since this run started (since; the
// zero time bounds nothing): a resume keeps the session id, so an earlier
// run's `/exit d` stays its last prompt until the resumed run types one. A
// record or history it cannot read is logged and keeps the shell: a terminal
// never closes on a guess.
func Closes(
	ctx context.Context,
	state *fleetdb.Store,
	engine pfmengine.ID,
	configDir, sessionID string,
	since time.Time,
) bool {
	records, err := state.KilledRecords(ctx)
	if err != nil {
		obs.Logger(ctx).Warn("exit-close: kill records unread; the shell stays unless the history asks a close",
			obs.FieldChat, sessionID, obs.FieldErr, err)
	} else if _, killed := records[sessionID]; killed {
		return true
	}
	if engine != pfmengine.Claude {
		return false
	}
	closes, err := HistoryAsksClose(configDir, sessionID, since)
	if errors.Is(err, errNoPrompt) {
		return false // nothing typed, so no `/exit d` either
	}
	if err != nil {
		obs.Logger(ctx).Warn("exit-close: prompt history unread; the shell stays",
			obs.FieldChat, sessionID, obs.FieldErr, err)
		return false
	}
	return closes
}

// ClearCloses reports whether the /clear that ended sessionID was typed as
// `/clear d` or `/clear e`, read from configDir's prompt history. A history it
// cannot read is logged and asks nothing: the /clear stays a plain clear.
func ClearCloses(ctx context.Context, configDir, sessionID string) bool {
	closes, err := HistoryAsksClearClose(configDir, sessionID)
	if err != nil {
		obs.Logger(ctx).Warn("exit-close: prompt history unread; the /clear stays a plain clear",
			obs.FieldChat, sessionID, obs.FieldErr, err)
		return false
	}
	return closes
}
