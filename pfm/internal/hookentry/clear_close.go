package hookentry

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/exitclose"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

const (
	clearCloseCommand = "clear-close"
	// clearCloseRecent is how long before the successor's start a typed
	// `/clear d` or `/clear e` still asks the gate to look: Claude Code appends
	// it to history.jsonl moments before the successor starts.
	clearCloseRecent = 30 * time.Second
	// clearCloseWait bounds the wait for the successor's transcript to name
	// its predecessor: Claude Code writes the file after its SessionStart hooks.
	clearCloseWait = 10 * time.Second
	clearClosePace = 100 * time.Millisecond
)

// clearCloseStart starts the detached clear-close finisher; a test replaces it.
var clearCloseStart = func(argv []string) error { return startDetachedWith(argv) }

// clearCloseHandOff hands a /clear successor to the detached `pfm internal
// clear-close` when some chat just typed `/clear d` or `/clear e`, so that
// finisher ends this chat, pane and terminal, as the e word does
// (ExitIntercept). The decision runs detached because the successor's
// transcript, the one record naming its predecessor, is written only after
// this hook returns; it runs in the successor, never in the cleared session's
// SessionEnd, because a /clear moves the seat to its successor before a
// finisher started there could prove its kill target. The cleared session
// keeps the plain clear's hide (clear-kill). A plain /clear starts nothing.
func clearCloseHandOff(payload clearNamePayload, stderr io.Writer, runtime config.Runtime, kill KillFront) {
	if kill == nil || payload.Path == "" {
		return
	}
	configDir := claudeplugin.ConfigDirIn(paths.OSEnv{}, runtime.Paths.Home)
	typed, err := exitclose.HistoryTypedClearClose(configDir, clock.Real.Now().Add(-clearCloseRecent))
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal clear-name: successor %s: /clear e not checked (fail-open): %v\n",
			payload.SessionID, err)
		return
	}
	if !typed {
		return
	}
	if err := clearCloseStart(
		[]string{internalCommand, clearCloseCommand, payload.SessionID, payload.Path},
	); err != nil {
		fmt.Fprintf(stderr, "pfm internal clear-name: successor %s: /clear e not checked (fail-open): %v\n",
			payload.SessionID, err)
	}
}

// ClearClose is `pfm internal clear-close {successor} {transcript}`: once the
// successor's transcript names the session it was cleared from, it ends the
// successor with the kill front's `--exit` when that session's last typed
// prompt is `/clear d` or `/clear e`, and does nothing for any other. Every
// failure is a warning in pfm's log and one stderr line, exit 1; the chat then
// stays open, only cleared.
func ClearClose(args []string, stderr io.Writer, runtime config.Runtime, kill KillFront) int {
	return clearCloseWith(args, stderr, runtime, kill, clock.Real)
}

func clearCloseWith(args []string, stderr io.Writer, runtime config.Runtime, kill KillFront, c clock.Clock) int {
	if len(args) != 2 || !engine.IsUUID(args[0]) || !filepath.IsAbs(args[1]) {
		fmt.Fprintln(stderr, "usage: pfm internal clear-close {successor session id} {absolute transcript path}")
		return 2
	}
	successor, path := args[0], args[1]
	ctx, cancel := clock.WithTimeout(context.Background(), c, clearCloseWait)
	defer cancel()
	fail := func(err error) int {
		obs.Logger(ctx).Warn("clear-close: /clear e did not end the chat, only cleared it",
			obs.FieldChat, successor, obs.FieldErr, err)
		fmt.Fprintf(
			stderr,
			"pfm internal clear-close: successor %s: /clear e did not end the chat, only cleared it: %v\n",
			successor,
			err,
		)
		return 1
	}
	cleared, err := clearedFromOnceWritten(ctx, c, path)
	if err != nil {
		return fail(err)
	}
	if !exitclose.ClearCloses(ctx, claudeplugin.ConfigDirIn(paths.OSEnv{}, runtime.Paths.Home), cleared) {
		return 0
	}
	killCtx, cancelKill := clock.WithTimeout(context.Background(), c, promptHookDeadline)
	defer cancelKill()
	var captured bytes.Buffer
	if kill(killCtx, []string{"--exit", successor}, &captured, &captured, runtime) != 0 {
		return fail(fmt.Errorf("kill refused: %s", bytes.TrimSpace(captured.Bytes())))
	}
	return 0
}

// clearedFromOnceWritten polls the successor transcript at path until it
// names the session it was cleared from, or ctx ends.
func clearedFromOnceWritten(ctx context.Context, c clock.Clock, path string) (string, error) {
	for {
		cleared, err := transcript.FileClearedFrom(path)
		if err == nil && cleared != "" {
			return cleared, nil
		}
		if sleepErr := c.Sleep(ctx, clearClosePace); sleepErr != nil {
			if err == nil {
				err = errors.New("it names no cleared session")
			}
			return "", fmt.Errorf("successor transcript %s, after waiting %s: %w", path, clearCloseWait, err)
		}
	}
}
