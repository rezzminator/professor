package chat

import (
	"context"
	"errors"
	"fmt"
	"io"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// NameResolver is the fleet roster rung of call's target resolution, shared
// by `pfm chat call`, its preview, and MCP call/capture: one read of
// the composed fleet, reduced to addressable live seats. A roster miss is
// pfmcall.CodeUnknown so the engine continues through the raw pane fallbacks a
// fresh Codex seat needs before it writes its first rollout; a scan that could
// not run is an error, never a miss.
type NameResolver struct {
	Runtime *pfmconfig.Runtime
}

// ResolveName matches name against the live roster (exact before prefix, a
// genuine collision refused as ambiguous); a requiredEngine keeps only that
// engine's seats. An OpenCode chat with no seat is also a target while a Herdr
// window the user opened shows it.
func (resolver NameResolver) ResolveName(
	ctx context.Context,
	name, requiredEngine string,
) (pfmcall.Target, int, string, error) {
	rows, err := Rows(ctx, io.Discard, resolver.Runtime)
	if err != nil {
		return pfmcall.Target{}, pfmcall.CodeUndelivered, "", fmt.Errorf("resolve roster name %q: %w", name, err)
	}
	values, err := resolver.paths()
	if err != nil {
		return pfmcall.Target{}, pfmcall.CodeUndelivered, "", fmt.Errorf("resolve roster name %q: %w", name, err)
	}
	target, code, detail, err := rosterTarget(values, rows, requiredEngine, name)
	if err != nil || code != pfmcall.CodeUnknown ||
		requiredEngine != "" && requiredEngine != string(pfmengine.OpenCode) {
		return target, code, detail, err
	}
	// The newest chat of that name has no live seat. One OpenCode shows in a
	// window the user opened by hand runs all the same.
	dead, found, matchErr := Match(engineRows(rows, string(pfmengine.OpenCode)), name)
	if matchErr != nil || !found || dead.Live {
		return target, code, detail, err // rosterTarget answered these already
	}
	window, err := handStartedOpenCode(ctx, values, dead)
	if err != nil {
		return pfmcall.Target{}, pfmcall.CodeUndelivered, "", fmt.Errorf("resolve roster name %q: %w", name, err)
	}
	if !window.Live {
		return target, code, detail, nil
	}
	return pfmcall.Target{
		Backend: window.Backend, HerdrWorkspace: window.HerdrWorkspace, SocketPath: window.Socket,
		Pane: window.Pane, Engine: string(window.Engine), Name: window.Name, ID: window.ID,
	}, 0, "", nil
}

// engineRows are the rows of requiredEngine, every row when it is empty.
func engineRows(rows []compose.Row, requiredEngine string) []compose.Row {
	kept := make([]compose.Row, 0, len(rows))
	for index := range rows {
		if requiredEngine == "" || string(compose.EngineForKind(rows[index].Kind)) == requiredEngine {
			kept = append(kept, rows[index])
		}
	}
	return kept
}

// rosterTarget is ResolveName over an already-read roster. Only a live seat is
// a target; a name only dead rows answer to is still a miss — the raw pane
// rungs may yet find a fresh seat — but the miss names the newest dead chat
// and says it is dead, so it never reads as a chat that does not exist.
func rosterTarget(
	values paths.Values,
	rows []compose.Row,
	requiredEngine, name string,
) (pfmcall.Target, int, string, error) {
	target, code, detail, err := seatTarget(values, liveSeats(rows, requiredEngine), name)
	if err != nil || code != pfmcall.CodeUnknown {
		return target, code, detail, err
	}
	dead, found, err := Match(engineRows(rows, requiredEngine), name)
	if err != nil {
		var ambiguous *resolve.RosterAmbiguityError
		if errors.As(err, &ambiguous) {
			return pfmcall.Target{}, pfmcall.CodeUnknown, fmt.Sprintf(
				"%q matched no live chat; its dead matches are tied: %s", name, ambiguous.Error(),
			), nil
		}
		return pfmcall.Target{}, pfmcall.CodeUndelivered, "", fmt.Errorf("resolve dead roster name %q: %w", name, err)
	}
	if !found || dead.Live {
		return pfmcall.Target{}, pfmcall.CodeUnknown, "", nil
	}
	socket := dead.Socket
	if socket == "" {
		socket = "none"
	}
	return pfmcall.Target{}, pfmcall.CodeUnknown, fmt.Sprintf(
		"%q matched no live chat; its newest match is dead: thread id %s (socket %s, name %q)",
		name, dead.ID, socket, dead.Name,
	), nil
}

// paths is the runtime's resolved paths — the ones its scan read — or the
// environment's when the resolver carries no runtime.
func (resolver NameResolver) paths() (paths.Values, error) {
	if resolver.Runtime != nil {
		return resolver.Runtime.Paths, nil
	}
	return paths.Resolve()
}

// seatTarget is ResolveName over an already-read roster of live seats; the
// seat's socket is addressed under values' tmux directory.
func seatTarget(values paths.Values, seats []compose.Row, name string) (pfmcall.Target, int, string, error) {
	chat, found, err := Match(seats, name)
	if err != nil {
		var ambiguous *resolve.RosterAmbiguityError
		if errors.As(err, &ambiguous) {
			return pfmcall.Target{}, pfmcall.CodeAmbiguous, ambiguous.Error(), nil
		}
		return pfmcall.Target{}, pfmcall.CodeUndelivered, "", err
	}
	if !found {
		return pfmcall.Target{}, pfmcall.CodeUnknown, "", nil
	}
	socketPath, err := targetSocket(values, chat.Backend, chat.Socket)
	if err != nil {
		return pfmcall.Target{}, pfmcall.CodeUndelivered, "", fmt.Errorf("roster seat %q socket: %w", chat.Name, err)
	}
	pane := chat.Pane
	if pane == "" && chat.Backend != spawn.BackendHerdr {
		pane = chat.Session
	}
	return pfmcall.Target{
		Backend: chat.Backend, SeatID: chat.SeatID, HerdrWorkspace: chat.HerdrWorkspace,
		SocketPath: socketPath,
		Pane:       pane,
		Engine:     string(chat.Engine),
		Name:       chat.Name,
		ID:         chat.ID,
		Session:    chat.Session,
	}, 0, "", nil
}

// SenderName is the roster read backwards for the chat at identity's seat —
// the name a peer's call resolves first. found=false is an answer: the seat
// is not in the roster, or its rows disagree.
func (resolver NameResolver) SenderName(
	ctx context.Context,
	identity resolve.Identity,
) (string, bool, error) {
	rows, err := Rows(ctx, io.Discard, resolver.Runtime)
	if err != nil {
		return "", false, fmt.Errorf("name sender seat %s: %w", identity.Session, err)
	}
	name, found := resolve.ResolveRosterSeat(RosterCandidates(liveSeats(rows, "")), identity)
	return name, found, nil
}

// liveSeats reduces the composed fleet to addressable live seats: live, not
// killed, on a socket, with a pane or session (or a native reservation whose
// pane has not been published yet). A killed seat
// never answers to its name — the name usually lives on in its replacement,
// and a tombstone must not turn that into an ambiguity. A requiredEngine
// keeps only that engine's rows.
func liveSeats(rows []compose.Row, requiredEngine string) []compose.Row {
	seats := make([]compose.Row, 0, len(rows))
	for index := range rows {
		row := rows[index]
		if !row.Kind.IsAddressable() || row.Killed || row.Socket == "" ||
			(row.PaneID == "" && row.SessionName == "" && (row.Backend != spawn.BackendHerdr || row.SeatID == "")) ||
			(requiredEngine != "" && string(compose.EngineForKind(row.Kind)) != requiredEngine) {
			continue
		}
		seats = append(seats, row)
	}
	return seats
}
