package hookentry

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/exitclose"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// clearClose ends the chat, pane and terminal, as the e word does
// (ExitIntercept), when the /clear that started this successor was typed as
// `/clear d` or `/clear e`. It runs in the successor, never in the cleared
// session's SessionEnd: the kill pins the seat's session, and a /clear moves
// the seat to its successor before a finisher started earlier could act. The
// cleared session keeps the plain clear's hide (clear-kill). A successor
// whose transcript names no cleared session asks nothing and is only logged:
// every plain /clear reaches here. A refused kill is one stderr line; the chat
// then stays open, only cleared.
func clearClose(payload clearNamePayload, stderr io.Writer, runtime config.Runtime, kill KillFront) {
	if kill == nil || payload.Path == "" {
		return
	}
	ctx, cancel := clock.WithTimeout(context.Background(), clock.Real, promptHookDeadline)
	defer cancel()
	cleared, err := transcript.FileClearedFrom(payload.Path)
	if err != nil || cleared == "" {
		obs.Logger(ctx).Debug("clear-name: successor names no cleared session; /clear e not checked",
			obs.FieldChat, payload.SessionID, obs.FieldErr, err)
		return
	}
	if !exitclose.ClearCloses(ctx, claudeplugin.ConfigDirIn(paths.OSEnv{}, runtime.Paths.Home), cleared) {
		return
	}
	var captured bytes.Buffer
	if kill(ctx, []string{"--self", "--exit"}, &captured, &captured, runtime) != 0 {
		fmt.Fprintf(stderr, "pfm internal clear-name: /clear e did not end the chat, only cleared it (fail-open): %s\n",
			bytes.TrimSpace(captured.Bytes()))
	}
}
