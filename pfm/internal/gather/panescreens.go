package gather

import (
	"context"
	"sync"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// paneScreens is a TmuxProbe for a gather that also needs its Claude panes'
// screens: listing a Claude server's panes brings the screen of its chat's
// active pane back in the same tmux process, and CapturePane answers that pane
// from it. Every other pane, and every server the joined call fails on, is asked
// as TmuxProbe asks it, so each answer and failure stays TmuxProbe's; a server
// that does not answer at all is named unresponsive without waiting it out twice.
type paneScreens struct {
	TmuxProbe
	mu      sync.Mutex
	screens map[string]string // socket \x00 pane id to screen
}

// screenLine separates the pane listing from the screen and names its pane. A
// listing line never reads alike: its fields are separated.
var screenLine = lazyregexp.MustCompile(`(?m)^pfm-screen (%\d+)\n`)

func newPaneScreens(probe TmuxProbe) *paneScreens {
	return &paneScreens{TmuxProbe: probe, screens: map[string]string{}}
}

func (tmux *paneScreens) ListPanes(ctx context.Context, socket string) ([]ProbePane, error) {
	id, known := pfmengine.FromSocket(socket)
	if !known || id != pfmengine.Claude || pfmtmux.NothingListens(ctx, tmux.socketPath(socket)) {
		return tmux.TmuxProbe.ListPanes(ctx, socket)
	}
	probeCtx, cancel := ProbeContext(ctx, tmux.socketPath(socket))
	defer cancel()
	chat := "=" + socket + ":" // a chat's session bears its socket's name
	output, err := tmux.probeCommand(probeCtx, socket,
		"list-panes", "-a", "-F", paneFormat, ";",
		"display-message", "-p", "-t", chat, "pfm-screen #{pane_id}", ";",
		"capture-pane", "-p", "-J", "-t", chat,
	).Output()
	if unresponsive := Unresponsive(ctx, probeCtx, socket); err != nil && unresponsive != nil {
		return nil, unresponsive
	}
	at := screenLine.FindSubmatchIndex(output)
	if err != nil || at == nil {
		// No server, no session of that name, an older tmux: the plain listing says which.
		return tmux.TmuxProbe.ListPanes(ctx, socket)
	}
	tmux.mu.Lock()
	tmux.screens[socket+"\x00"+string(output[at[2]:at[3]])] = string(output[at[1]:])
	tmux.mu.Unlock()
	return parseTmuxPanes(socket, output[:at[0]])
}

func (tmux *paneScreens) CapturePane(ctx context.Context, socket, paneID string) (string, error) {
	tmux.mu.Lock()
	screen, held := tmux.screens[socket+"\x00"+paneID]
	tmux.mu.Unlock()
	if held {
		return screen, nil
	}
	return tmux.TmuxProbe.CapturePane(ctx, socket, paneID)
}
