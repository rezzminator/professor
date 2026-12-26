package call

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// OpenCodeWindow is one Herdr pane running OpenCode and the chat it shows.
type OpenCodeWindow struct {
	Pane herdr.TabPane
	// Session is the main chat the window is proved to show, a sub-agent's
	// session standing for its main one; its ID is empty while none is proved.
	Session index.OpenCodeSessionRows
	// Could are the main chats the window may show when Session is not proved,
	// by id; empty on OpenCode's home screen, and where no store pfm reads holds
	// the title.
	Could []string
	// Home is a window at OpenCode's home screen: a message typed there would
	// start another chat.
	Home bool
}

// OpenCodeWindows reads the chat of every pane of the Herdr server at socket
// that runs OpenCode, started by pfm or not, leaving out the panes skip names.
// A window that has not said what it shows is left out. Panes Herdr listed
// without their identity are a *herdr.IncompleteTabPanesError beside the rest;
// a store or screen that could not be read is its own error, never that one.
func OpenCodeWindows(
	ctx context.Context, values paths.Values, socket string, skip func(pane string) bool,
) ([]OpenCodeWindow, error) {
	panes, err := herdr.ReadTabPanes(ctx, socket)
	var incomplete *herdr.IncompleteTabPanesError
	if err != nil && !errors.As(err, &incomplete) {
		return nil, err
	}
	panes = slices.DeleteFunc(panes, func(pane herdr.TabPane) bool {
		return pane.Agent != herdr.Label(pfmengine.OpenCode) || pane.Title == "" || skip(pane.Pane)
	})
	if len(panes) == 0 {
		return nil, err
	}
	store, storeErr := readOpenCodeLineages(ctx, values.Roots[pfmengine.OpenCode])
	if storeErr != nil {
		return nil, storeErr
	}
	windows := make([]OpenCodeWindow, 0, len(panes))
	for i := range panes {
		window, windowErr := store.window(ctx, socket, panes[i])
		if windowErr != nil {
			return windows, windowErr
		}
		windows = append(windows, window)
	}
	return windows, err
}

// openCodeLineages are the sessions of every OpenCode store, with the store of each.
type openCodeLineages struct {
	sessions map[string]index.OpenCodeSessionRows
	root     map[string]string
}

func readOpenCodeLineages(ctx context.Context, roots []string) (openCodeLineages, error) {
	store := openCodeLineages{sessions: map[string]index.OpenCodeSessionRows{}, root: map[string]string{}}
	for _, root := range roots {
		sessions, err := index.ReadOpenCodeLineage(ctx, root)
		if errors.Is(err, index.ErrNoOpenCodeStore) {
			continue
		}
		if err != nil {
			return store, err
		}
		for i := range sessions {
			store.sessions[sessions[i].ID], store.root[sessions[i].ID] = sessions[i], root
		}
	}
	return store, nil
}

// main is the main session id descends from, itself for a main one.
func (store openCodeLineages) main(id string) (index.OpenCodeSessionRows, bool) {
	session, held := store.sessions[id]
	for range store.sessions { // bounded: a parent loop ends too
		if !held || session.ParentID == "" {
			break
		}
		session, held = store.sessions[session.ParentID]
	}
	return session, held && session.ParentID == ""
}

// window names the chat pane shows. The title settles it when one chat alone
// bears it; several, or none named yet, are told apart by the texts on screen.
func (store openCodeLineages) window(
	ctx context.Context, socket string, pane herdr.TabPane,
) (OpenCodeWindow, error) {
	window := OpenCodeWindow{Pane: pane}
	untitled := pane.Title == gather.OpenCodeUntitledPane
	shown, mains := []string{}, map[string]bool{}
	for id := range store.sessions {
		session := store.sessions[id]
		if untitled && !gather.OpenCodeUntitled(session.Title) ||
			!untitled && !gather.OpenCodePaneShows(gather.OpenCodePaneName(pane.Title), session.Title) {
			continue
		}
		if main, held := store.main(id); held {
			shown, mains[main.ID] = append(shown, id), true
		}
	}
	if len(mains) == 0 && !untitled {
		return window, nil
	}
	proved := ""
	if !untitled && len(mains) == 1 {
		proved = shown[0]
	} else {
		screen, _, err := herdrReadPane(
			ctx,
			Target{SocketPath: socket, Pane: pane.Pane},
			herdrRecentLines,
			"visible",
			"",
		)
		if err != nil {
			return window, fmt.Errorf("tell the chat of OpenCode window %s: %w", pane.Pane, err)
		}
		transcript := openCodeTranscript(openCodeComposer(screen, false))
		if window.Home = untitled && openCodeLetters(transcript) == ""; window.Home {
			return window, nil
		}
		texts, err := store.texts(ctx, shown)
		if err != nil {
			return window, err
		}
		if proved = openCodeShownBy(transcript, texts); proved == "" {
			for id := range mains {
				window.Could = append(window.Could, id)
			}
			slices.Sort(window.Could)
			return window, nil
		}
	}
	window.Session, _ = store.main(proved)
	return window, nil
}

// texts are the texts of the sessions ids names, each read from its own store.
func (store openCodeLineages) texts(ctx context.Context, ids []string) (map[string][]index.OpenCodeText, error) {
	byRoot, all := map[string][]string{}, map[string][]index.OpenCodeText{}
	for _, id := range ids {
		byRoot[store.root[id]] = append(byRoot[store.root[id]], id)
	}
	for root, held := range byRoot {
		texts, err := index.ReadOpenCodeTexts(ctx, root, held)
		if err != nil {
			return nil, err
		}
		for _, id := range held {
			all[id] = texts[id]
		}
	}
	return all, nil
}

// openCodeTranscript is the transcript of a projected screen: the composer row,
// the border and the footer redraw on their own, so they are no evidence.
func openCodeTranscript(screen string) string {
	lines := strings.Split(screen, "\n")
	if composer := composerLastLine(screen); composer != "" {
		for at := len(lines) - 1; at >= 0; at-- {
			if lines[at] == composer {
				lines = append(lines[:at], lines[at+1:]...)
				break
			}
		}
	}
	if end := openCodeBorderRow(lines); end >= 0 {
		lines = lines[:end]
	}
	return strings.Join(lines, "\n")
}
