package chat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// startScreenLines is how many of a starting chat's last written lines a timed-out await quotes.
const startScreenLines = 12

// StartHoldReport is the one wording of a held start: the live chat, the dialog and how to answer it.
func StartHoldReport(chat headless.Chat, socket string, hold pfmcall.StartHold) string {
	return fmt.Sprintf(
		"%s is alive in pane %s (%s), held at %s; open it with `pfm chat open %s` and %s; pfm left it unanswered",
		chat.Name, PaneTarget(chat), socket, hold.Dialog, cmdparse.Quote(chat.Handle()), hold.Cure,
	)
}

// RetryLaunchPrompt retries a launch prompt sitting typed-but-unsent (pfmcall.RescueLaunchPrompt) and
// reports what it did, not whether the model answered: the caller re-proves that against the engine's own
// transcript. A held start is an error wrapping headless.ErrStartHeld; a chat it cannot find gets no key.
func RetryLaunchPrompt(
	ctx context.Context,
	handle string,
	runtime *pfmconfig.Runtime,
	clk clock.Clock,
	settle time.Duration,
) (pfmcall.RescueOutcome, error) {
	chat, found, err := Resolve(ctx, handle, io.Discard, runtime)
	if err != nil || !found || !chat.Live {
		return pfmcall.RescueNotSent, err
	}
	socketPath, err := paths.SocketPath(chat.Socket)
	if err != nil {
		return pfmcall.RescueNotSent, err
	}
	outcome, hold, err := pfmcall.RescueLaunchPrompt(
		ctx, pfmcall.TmuxCaller{}, chat.Engine, socketPath, PaneTarget(chat), clk, settle,
	)
	if outcome == pfmcall.RescueStartHeld {
		return outcome, fmt.Errorf("%w: %s", headless.ErrStartHeld, StartHoldReport(chat, socketPath, hold))
	}
	return outcome, err
}

// LookAtStart reads a starting chat for headless.Await: its state as `pfm chat status` tells it, its screen,
// and the dialog holding a Codex or OpenCode start (Claude's folder trust is CheckAwait's). It only
// observes: every dialog is the human's decision.
func LookAtStart(runtime *pfmconfig.Runtime) func(context.Context, headless.Chat) (headless.StartLook, error) {
	return func(ctx context.Context, chat headless.Chat) (headless.StartLook, error) {
		screen, socket, err := awaitScreen(ctx, chat, runtime)
		if err != nil {
			return headless.StartLook{}, err
		}
		look := headless.StartLook{Screen: action.PaneWords(writtenLines(screen), startScreenLines)}
		if status, err := InspectSeat(ctx, runtime, chat, clock.Real.Now(), nil); err != nil {
			look.State = fmt.Sprintf("in an unread state (%v)", err)
		} else {
			look.State = strings.TrimSpace(status.State + " " + status.StateSource)
		}
		if hold, held := pfmcall.StartHoldShown(chat.Engine, screen); held {
			look.Hold = StartHoldReport(chat, socket, hold)
		}
		return look, nil
	}
}

// AskStart checks a live chat can be asked and returns the wait's start, taken before the message is sent. A
// Codex or OpenCode record with nothing in it may be a start held at a dialog, where typing the message would
// answer the dialog: that is looked at first (headless.ErrStartHeld), and the wait looks too.
func AskStart(ctx context.Context, runtime *pfmconfig.Runtime, chat headless.Chat) (headless.AwaitOptions, error) {
	if err := CheckAwait(ctx, chat, runtime); err != nil {
		return headless.AwaitOptions{}, err
	}
	options, err := headless.Frontier(ctx, chat, runtime.Paths.Roots[pfmengine.OpenCode])
	if err != nil || options.Offset != 0 || chat.Engine == pfmengine.Claude {
		return options, err
	}
	options.Look = LookAtStart(runtime)
	look, err := options.Look(ctx, chat)
	if err == nil && look.Hold != "" {
		err = fmt.Errorf("%w: %s", headless.ErrStartHeld, look.Hold)
	}
	return options, err
}

// writtenLines drops a screen's rules, borders and logo rows, which say nothing.
func writtenLines(screen string) string {
	var lines []string
	for _, line := range strings.Split(screen, "\n") {
		if strings.ContainsFunc(line, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// awaitScreen reads a chat's visible screen, on either host, and names the socket it read.
func awaitScreen(
	ctx context.Context,
	chat headless.Chat,
	runtime *pfmconfig.Runtime,
) (screen, socket string, err error) {
	engine, err := NewCallEngine(false, runtime)
	if err != nil {
		return "", "", fmt.Errorf("check %s before waiting: %w", chat.Name, err)
	}
	socket = chat.Socket
	if chat.Backend != spawn.BackendHerdr {
		values, err := targetPaths(runtime)
		if err != nil {
			return "", "", fmt.Errorf("resolve %s wait paths: %w", chat.Name, err)
		}
		socket, err = values.SocketUnder(socket)
		if err != nil {
			return "", "", fmt.Errorf("resolve %s wait socket: %w", chat.Name, err)
		}
	}
	target := pfmcall.Target{
		Backend: chat.Backend, SeatID: chat.SeatID, SocketPath: socket,
		Pane: PaneTarget(chat), Engine: string(chat.Engine),
	}
	// Recent output can retain a dismissed trust selector while Claude is
	// already answering: only the visible screen describes a live dialog.
	screen, err = engine.CaptureScreen(ctx, target)
	if err != nil {
		return "", "", fmt.Errorf("read %s pane %s before waiting: %w", chat.Name, PaneTarget(chat), err)
	}
	return screen, socket, nil
}

// Resolve through the durable seat ID: reporters may replace a raw planner's
// provisional session identity before its first transcript appears.
func nativeBirthTarget(
	ctx context.Context,
	initial fleetdb.Seat,
	runtime *pfmconfig.Runtime,
) (target headless.Chat, found bool, returnErr error) {
	db := fleetdb.OpenSharedState(ctx, runtime.Paths)
	defer func() { returnErr = errors.Join(returnErr, db.Close()) }()
	seat, found, err := db.Seat(ctx, initial.SeatID)
	if err != nil || !found {
		return target, found, err
	}
	seat, alive, err := nativeAlive(ctx, seat, runtime.Paths)
	if errors.Is(err, gather.ErrHerdrProofPersistence) {
		// The launching seat-host may publish its birth during our proof.
		// Reprove the current row once; never turn a CAS refusal into death.
		seat, alive, err = nativeAlive(ctx, seat, runtime.Paths)
	}
	if err != nil {
		return target, false, fmt.Errorf("prove native await seat %s: %w", seat.SeatID, err)
	}
	target = headless.Chat{
		ID: seat.SessionID, SeatID: seat.SeatID, Engine: pfmengine.ID(seat.Engine),
		Backend: spawn.BackendHerdr, Name: seat.Name, Socket: seat.HerdrSocket,
		Pane: seat.HerdrPane, Live: alive, HerdrWorkspace: seat.HerdrWorkspace,
	}
	if err := CheckAwait(ctx, target, runtime); err != nil {
		return target, true, err
	}
	if !alive {
		return target, true, nil
	}
	if target.Engine == pfmengine.Claude {
		index, err := store.Open()
		if err != nil {
			return target, true, err
		}
		defer func() { returnErr = errors.Join(returnErr, index.Close()) }()
		record, indexed, err := index.Transcript(ctx, seat.SessionID)
		if err != nil {
			return target, true, err
		}
		if indexed {
			target.Path, target.CWD = record.Path, record.CWD
			return target, true, nil
		}
	}
	rows, err := Rows(ctx, io.Discard, runtime)
	if err != nil {
		return target, true, err
	}
	for i := range rows {
		row := &rows[i]
		if row.SeatID == seat.SeatID {
			target.Path, target.CWD = row.Path, row.CWD
			break
		}
	}
	// No transcript yet is a live startup seat, not an absent conversation.
	return target, true, nil
}
