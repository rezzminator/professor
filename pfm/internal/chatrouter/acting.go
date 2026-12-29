package chatrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// The verbs that act on a chat. Each resolves its target first, so an old name pfm still knows finds
// the chat, and then acts on the session id crosschat answered with.

// verbKill is the one lifecycle verb whose line names the pane it closes.
const verbKill = "kill"

// address is the id a resolved chat is acted on by.
func (row resolved) address() string {
	if row.SessionID != "" {
		return row.SessionID
	}
	return row.ChatID
}

// act runs one request and reads its refusal as pfm's for target.
func act(ctx context.Context, server *conn, request Request, target string) (Answer, error) {
	answer, err := server.ask(ctx, request)
	if err == nil && answer.Exit != 0 {
		err = refuseChat(answer, target)
	}
	return answer, err
}

// stop runs a lifecycle verb on the resolved target and returns crosschat's outcome with the chat, a killed
// one with the seat it had.
func (verbs Verbs) stop(
	ctx context.Context, tool, target string, flags map[string]any,
) (row resolved, outcome string, err error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return row, "", err
	}
	defer server.close()
	if row, err = verbs.resolved(ctx, server, target); err != nil {
		return row, "", err
	}
	if tool == verbKill {
		// Read before the kill: crosschat's worker may close the pane before pfm has the answer, and Herdr
		// then no longer knows which pane showed the terminal.
		row.Seat = verbs.seat(ctx, row.Terminal)
	}
	answer, err := act(ctx, server, newRequest(tool, flags, row.address()), target)
	if err != nil {
		return row, "", err
	}
	var result struct {
		Outcome string `json:"outcome"`
	}
	if err := json.Unmarshal(answer.JSON, &result); err != nil {
		return row, "", fmt.Errorf("read crosschat %s: %w", tool, err)
	}
	return row, result.Outcome, nil
}

// killLine is chat.KillOutcome for crosschat's kill of row: a chat it only hid, or one in no terminal,
// closes no pane.
func killLine(row resolved, outcome string) string {
	socket := row.Seat.SocketPath
	if row.Seat.Backend == terminalTmux {
		socket = filepath.Base(socket) // a tmux socket's -L name
	}
	if outcome == "hidden" {
		socket = ""
	}
	return chat.KillOutcome(row.address(), socket, row.Seat.Pane, true)
}

// mirrorKill writes a kill crosschat took into pfm's ledger; a ledger that fails costs a warning, the kill stands.
func (verbs Verbs) mirrorKill(ctx context.Context, row resolved) {
	if err := verbs.LedgerKill(ctx, row.SessionID); err != nil {
		fmt.Fprintf(verbs.Warnings, "pfm: kill ledger: %v; `pfm ls` may still list %s\n", err, row.address())
	}
}

// retireSeat drops the tmux seat of a chat stopped from outside: an engine stopped before its session started
// has no SessionEnd hook to do it.
func (verbs Verbs) retireSeat(ctx context.Context, row resolved) {
	seat := seatOf(row.Terminal)
	if seat.Backend != terminalTmux || verbs.Runtime == nil {
		return
	}
	verbs.dropSeat(ctx, row, func(state *fleetdb.Store) error {
		return spawn.DeleteTmuxSeat(ctx, state, filepath.Base(seat.SocketPath))
	})
}

// retireHerdrSeat drops the Herdr seat of a chat that has ended, with its recipe and branch: the pane crosschat
// closed took the seat's supervisor with it, and a seat left behind reads as a chat whose pane was lost. A seat
// with an end pending is its ender's: pfm restart keeps it (chat.EndForRestart).
func (verbs Verbs) retireHerdrSeat(ctx context.Context, row resolved) {
	terminal := seatOf(row.Terminal)
	if terminal.Backend != spawn.BackendHerdr || verbs.Runtime == nil {
		return
	}
	verbs.dropSeat(ctx, row, func(state *fleetdb.Store) error {
		seat, found, err := state.SeatBySession(ctx, row.SessionID)
		if err != nil || !found || seat.HerdrTerminalID != terminal.Pane || seat.EndPending {
			return err
		}
		return spawn.RetireHerdrSeatRecords(ctx, state, verbs.Runtime.Paths.SIDDir, seat.SeatID)
	})
}

func (verbs Verbs) dropSeat(ctx context.Context, row resolved, drop func(*fleetdb.Store) error) {
	state := fleetdb.OpenSharedState(ctx, verbs.Runtime.Paths)
	if err := errors.Join(drop(state), state.Close()); err != nil {
		fmt.Fprintf(verbs.Warnings, "pfm: retire the seat of %s: %v\n", row.address(), err)
	}
}

// isSelf reports a target crosschat finds by the process that asks.
func isSelf(target string) bool { return target == "self" || target == "me" }

// Kill hides the chat and stops it, at once unless it is the calling chat, which stops when the turn
// that asked ends. The line it returns says what was closed.
func (verbs Verbs) Kill(ctx context.Context, target string) (string, error) {
	flags := map[string]any{}
	if !isSelf(target) {
		flags["now"] = true
	}
	row, outcome, err := verbs.stop(ctx, verbKill, target, flags)
	if err != nil {
		return "", err
	}
	verbs.mirrorKill(ctx, row)
	if !isSelf(target) {
		verbs.retireSeat(ctx, row)
	}
	return killLine(row, outcome), nil
}

// Exit is the calling chat ending itself: a kill that waits for its turn to end.
func (verbs Verbs) Exit(ctx context.Context, self headless.Chat) (string, error) {
	target := self.ID
	if target == "" {
		address, err := FoundAddress(self, verbs.Runtime.Paths)
		if err != nil {
			return "", err
		}
		target = address
	}
	row, outcome, err := verbs.stop(ctx, verbKill, target, nil)
	if err != nil {
		return "", err
	}
	verbs.mirrorKill(ctx, row)
	return killLine(row, outcome), nil
}

// Unkill brings a killed chat back, or clears its pending kill; a chat with neither is refused. It
// returns the chat's session id.
func (verbs Verbs) Unkill(ctx context.Context, target string) (string, error) {
	row, outcome, err := verbs.stop(ctx, "unkill", target, nil)
	if err != nil {
		return "", err
	}
	// A kill from before crosschat held the chat stands in pfm's ledger alone.
	lifted, err := verbs.LedgerUnkill(ctx, row.SessionID)
	if err != nil {
		return "", fmt.Errorf("unkill %s: %w", row.address(), err)
	}
	if outcome == "none" && !lifted {
		return "", pfmcall.Refusal{
			Status: pfmcall.StatusError, Code: 1,
			Message: row.address() + " is not killed; nothing was unkilled",
		}
	}
	return row.address(), nil
}

// End stops a running chat now and returns its session id.
func (verbs Verbs) End(ctx context.Context, target string) (string, error) {
	row, _, err := verbs.stop(ctx, "end", target, nil)
	if err != nil {
		return "", err
	}
	verbs.retireSeat(ctx, row)
	verbs.retireHerdrSeat(ctx, row)
	return row.address(), nil
}

// Name renames a running chat and returns its session id.
func (verbs Verbs) Name(ctx context.Context, target, name string) (string, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return "", err
	}
	defer server.close()
	row, err := verbs.resolved(ctx, server, target)
	if err != nil {
		return "", err
	}
	if row.State == stateEnded {
		return "", pfmcall.NotRunning(target)
	}
	request := newRequest("name", map[string]any{keyChat: row.address()}, name)
	if _, err := act(ctx, server, request, target); err != nil {
		return "", err
	}
	// crosschat renames the window only: the exact name the status line and the window hook read is pfm's.
	if seat := seatOf(row.Terminal); seat.Backend == terminalTmux {
		tmux := gather.TmuxProbe{TmuxDir: filepath.Dir(seat.SocketPath)}
		if err := tmux.RenameWindow(ctx, gather.WindowRename{
			Socket: filepath.Base(seat.SocketPath), WindowID: seat.Pane,
			TargetName: gather.WindowNameFor(name), ChatName: name,
		}); err != nil {
			fmt.Fprintf(
				verbs.Warnings,
				"pfm chat name: the chat is renamed, its window's stored name is not: %v\n",
				err,
			)
		}
	}
	return row.address(), nil
}

// askCodes are the exits `crosschat ask` ends on with its result printed: ended during the wait, timed out,
// not delivered, interleaved, turn error.
var askCodes = []int{codeNotRunning, 5, pfmcall.CodeUndelivered, 7, 8}
