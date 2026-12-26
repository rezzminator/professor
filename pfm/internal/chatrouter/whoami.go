package chatrouter

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chat"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// Whoami is one chat as pfm names it: target's, or with "" the chat this process runs inside.
func (verbs Verbs) Whoami(ctx context.Context, target string) (resolve.Identity, string, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return resolve.Identity{}, "", err
	}
	defer server.close()
	flags := map[string]any{flagJSON: true}
	if target != "" {
		flags[keyChat] = target
	}
	answer, err := words(ctx, server, newRequest("whoami", flags))
	if err != nil && target == "" && answer.Exit == codeUsage {
		return resolve.Identity{}, "", resolve.ErrNotInChat // pfm's own words, whatever crosschat's are
	}
	if err != nil {
		return resolve.Identity{}, "", err
	}
	var facts chatFacts
	if err := json.Unmarshal(answer.JSON, &facts); err != nil {
		return resolve.Identity{}, "", fmt.Errorf("read crosschat whoami: %w", err)
	}
	identity := resolve.Identity{
		Engine: string(pfmEngine(facts.Engine)), ID: facts.SessionID, Source: "crosschat", Session: facts.name(),
	}
	seat := verbs.seat(ctx, facts.Terminal)
	identity.SocketPath, identity.Pane = seat.SocketPath, seat.Pane
	switch seat.Backend {
	case terminalTmux:
		identity.SocketName = filepath.Base(seat.SocketPath)
		panes, err := verbs.Panes(ctx, seat.SocketPath)
		if err != nil {
			return identity, facts.name(), fmt.Errorf("read the tmux session of %s: %w", facts.name(), err)
		}
		pane, found := panes[seat.Pane]
		if !found {
			return identity, facts.name(), tmuxPaneClosed(seat.Pane, facts.name())
		}
		identity.Session = pane.Session
	case spawn.BackendHerdr:
		identity.Backend = spawn.BackendHerdr
	}
	return identity, facts.name(), nil
}

// Seat is a resolved chat's terminal seat, its tmux session name and session id.
type Seat struct {
	Target      chat.CallTarget
	Session, ID string
}

// Resolve is the live terminal seat of the chat target names; engine "" is any engine. An ended chat, or one
// of another engine, is no chat of that name; one with no terminal is refused as dead.
func (verbs Verbs) Resolve(ctx context.Context, target string, engine pfmengine.ID) (Seat, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return Seat{}, err
	}
	defer server.close()
	row, err := verbs.resolved(ctx, server, target)
	if err != nil {
		return Seat{}, err
	}
	if row.State == stateEnded || engine != "" && row.Engine != engineName(engine) {
		return Seat{}, pfmcall.UnknownChat(target)
	}
	seat := Seat{Target: verbs.seat(ctx, row.Terminal), ID: row.SessionID, Session: row.Name}
	if seat.Target.SocketPath == "" {
		return Seat{}, pfmcall.Refusal{
			Status: pfmcall.StatusDead, Code: pfmcall.CodeDead, Message: fmt.Sprintf("%q has no terminal", target),
		}
	}
	if seat.Target.Backend == terminalTmux {
		panes, err := verbs.Panes(ctx, seat.Target.SocketPath)
		if err != nil {
			return Seat{}, fmt.Errorf("read the tmux session of %q: %w", target, err)
		}
		pane, found := panes[seat.Target.Pane]
		if !found {
			return Seat{}, tmuxPaneClosed(seat.Target.Pane, target)
		}
		seat.Session = pane.Session
	}
	return seat, nil
}

// tmuxPaneClosed is a pane that closed after crosschat named it.
func tmuxPaneClosed(pane, name string) error {
	return fmt.Errorf("the tmux pane %s of %q is gone", pane, name)
}
