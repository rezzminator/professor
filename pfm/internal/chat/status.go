package chat

import (
	"context"
	"errors"
	"fmt"
	"time"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// StatusRequest selects one chat and the optional answers to attach.
type StatusRequest struct {
	Target string
	// Summary summarizes the last exchange (cached by transcript offset).
	Summary bool
	// Ask answers the chat's current status from its live pane capture and
	// last exchange — never cached, since a pane changes continuously.
	Ask bool
	// Engine and Model override the configured ask runner for Summary/Ask.
	Engine pfmengine.ID
	Model  string
	// Capture overrides the tmux pane read InspectSeat falls back to when the
	// transcript cannot decide working-vs-idle or blocked. Nil is the real
	// capture.
	Capture PaneCapture
}

// deadStatus is status for a chat found ended: dead, idle for no time, no error.
func deadStatus(status headless.Status) headless.Status {
	status.State, status.IdleSeconds, status.Error = headless.StateDead, 0, ""
	return status
}

func inspectTarget(
	ctx context.Context,
	runtime *pfmconfig.Runtime,
	target headless.Chat,
	now time.Time,
	capture PaneCapture,
	transcripts *transcript.Reader,
	observations ...*nativeStatusObservation,
) (headless.Status, error) {
	status, err := headless.InspectWith(ctx, target, now, transcripts)
	if err != nil {
		return headless.Status{}, err
	}
	pane, err := needsPaneState(target, status)
	if err != nil {
		return headless.Status{}, err
	}
	switch {
	case target.Backend == spawn.BackendHerdr && target.Live:
		status, err = statusFromHerdr(ctx, target, status, observations...)
	case pane:
		status, err = statusFromPane(ctx, target, status, capture, runtime)
	case awaitsPane(target, status):
		status, err = blockedFromPane(ctx, target, status, capture, runtime)
	}
	if errors.Is(err, gather.ErrServerGone) {
		// Its tmux server ended after the listing found it: a dead chat is a status, never an error.
		status, err = deadStatus(status), nil
	}
	if err != nil {
		if target.Backend == spawn.BackendHerdr {
			err = fmt.Errorf("read Herdr endpoint %s pane %s: %w", target.Socket, target.Pane, err)
		}
		return headless.Status{}, err
	}
	if target.Backend == spawn.BackendHerdr && !HandStarted(target) {
		effective, runtimeErr := pfmconfig.RuntimeOrDefault(runtime)
		if runtimeErr != nil {
			return headless.Status{}, runtimeErr
		}
		seat, found, seatErr := nativeSeat(ctx, effective, target.ID, target.SeatID)
		switch {
		case seatErr != nil:
			// The note is an optional suffix: an unread one says so, never fails the status.
			status.LostNote = fmt.Sprintf("loss note unknown: %v", seatErr)
		case found:
			status.LostNote = seat.LostNote
		}
	}
	return status.WithTurnStart(), nil
}
