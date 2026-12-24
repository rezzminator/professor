package chat

import (
	"context"
	"errors"
	"fmt"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// handStartedOpenCode is chat, or, when it is an OpenCode chat without a live
// seat, the same chat live in the Herdr window that shows it: one the user
// opened by hand, which no seat records. The terminal title is the window's one
// identity, so a title two sessions share names neither.
func handStartedOpenCode(ctx context.Context, values paths.Values, chat headless.Chat) (headless.Chat, error) {
	if chat.Live || chat.Engine != pfmengine.OpenCode {
		return chat, nil
	}
	socket, err := paths.HerdrServerSocket(paths.OSEnv{})
	if err != nil {
		return chat, fmt.Errorf("look for the Herdr window of %s: %w", chat.Name, err)
	}
	panes, err := herdr.ReadTabPanes(ctx, socket)
	var incomplete *herdr.IncompleteTabPanesError
	switch {
	case err == nil, errors.As(err, &incomplete):
	case herdr.SocketGone(err):
		return chat, nil // no Herdr server: no window
	default:
		return chat, fmt.Errorf("look for the Herdr window of %s: %w", chat.Name, err)
	}
	for i := range panes {
		shown := gather.OpenCodePaneName(openCodeWindowTitle(&panes[i]))
		if shown == "" {
			continue
		}
		session, sole, err := soleOpenCodeSession(ctx, values.Roots[pfmengine.OpenCode], shown)
		if err != nil {
			return chat, fmt.Errorf("look for the Herdr window of %s: %w", chat.Name, err)
		}
		if !sole || session.ID != chat.ID {
			continue
		}
		chat.Backend, chat.SeatID, chat.Socket, chat.Session = spawn.BackendHerdr, "", socket, ""
		chat.Pane, chat.HerdrWorkspace, chat.Name = panes[i].Pane, panes[i].Workspace, session.Title
		chat.Live = true
		return chat, nil
	}
	if incomplete != nil {
		// A pane Herdr listed without its identity may be the chat's window.
		return chat, fmt.Errorf("look for the Herdr window of %s: %w", chat.Name, incomplete)
	}
	return chat, nil
}

// soleOpenCodeSession is the one session of roots' stores a window showing the
// title shown can hold; sole is false for none and for several.
func soleOpenCodeSession(
	ctx context.Context, roots []string, shown string,
) (session index.OpenCodeSessionRows, sole bool, err error) {
	matches := 0
	for _, root := range roots {
		sessions, err := index.ReadOpenCodeLineage(ctx, root)
		if errors.Is(err, index.ErrNoOpenCodeStore) {
			continue
		}
		if err != nil {
			return index.OpenCodeSessionRows{}, false, err
		}
		for i := range sessions {
			if gather.OpenCodePaneShows(shown, sessions[i].Title) {
				session = sessions[i]
				matches++
			}
		}
	}
	return session, matches == 1, nil
}
