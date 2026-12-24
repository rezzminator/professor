package chat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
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

// InspectSeat is the one inspection door `pfm chat status`, `pfm chat ls`, MCP
// status and `pfm chat watch` share: headless.Inspect's verdict from the
// transcript and socket, then the pane evidence only the screen holds.
//
// headless.Inspect stays pure — transcript and socket only. A live chat it
// could read no turn for (OpenCode writes no transcript this process reads; a
// fresh Claude or Codex seat has not taken a turn yet) gets its state from the
// one place the evidence exists: its own pane. A live chat stuck on a tool call
// whose transcript has gone quiet reads the pane too, to tell a tool still
// running from a dialog holding it for its human (blocked).
//
// A status is polled, so each transcript is read from its end alone
// (transcript.StateReader).
func InspectSeat(
	ctx context.Context,
	runtime *pfmconfig.Runtime,
	target headless.Chat,
	now time.Time,
	capture PaneCapture,
) (headless.Status, error) {
	return inspectTarget(ctx, runtime, target, now, capture, transcript.StateReader())
}

// ListInspected is List followed by every listed row's inspection
// (InspectSeat).
// The statuses and errors run parallel to the result's Rows.
func ListInspected(
	ctx context.Context,
	runtime *pfmconfig.Runtime,
	request ListRequest,
	now time.Time,
	warn io.Writer,
) (ListResult, []headless.Status, []error, error) {
	listed, err := List(ctx, runtime, request, warn)
	if err != nil {
		return ListResult{}, nil, nil, err
	}
	statuses, errs := make([]headless.Status, len(listed.Rows)), make([]error, len(listed.Rows))
	for index := range listed.Rows {
		statuses[index], errs[index] = inspectTarget(
			ctx, runtime, FromRow(listed.Rows[index]), now, nil, transcript.StateReader())
	}
	return listed, statuses, errs, nil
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
	if target.Backend == spawn.BackendHerdr {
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

// Status inspects the target. A dead chat is a status, not an error: the
// caller reads status.Alive(). Summary-cache warnings go to warnings.
func Status(
	ctx context.Context,
	runtime *pfmconfig.Runtime,
	request StatusRequest,
	warnings io.Writer,
) (headless.Status, error) {
	target, err := Target(ctx, request.Target, runtime)
	if err != nil {
		return headless.Status{}, err
	}
	values, err := targetPaths(runtime)
	if err != nil {
		return headless.Status{}, err
	}
	if target, err = handStartedOpenCode(ctx, values, target); err != nil {
		return headless.Status{}, err
	}
	status, err := InspectSeat(ctx, runtime, target, clock.Real.Now(), request.Capture)
	if err != nil {
		return headless.Status{}, err
	}
	if !request.Summary && !request.Ask {
		return status, nil
	}
	machine, err := pfmconfig.RuntimeOrDefault(runtime)
	if err != nil {
		return headless.Status{}, err
	}
	if request.Summary {
		database, closeIndex, err := openFleetIndex(warnings)
		if err != nil {
			return headless.Status{}, err
		}
		summary := headless.Summarize(ctx, target, headless.SummaryOptions{
			Config: machine.Config, Database: database,
			Engine: request.Engine, Model: request.Model,
		})
		status.Summary = summary.Text
		status.SummaryCached = summary.Cached
		if summary.Warning != nil && warnings != nil {
			fmt.Fprintf(warnings, "pfm chat status: summary cleanup warning: %v\n", summary.Warning)
		}
		if err := closeIndex(); err != nil {
			return headless.Status{}, fmt.Errorf("close summary cache: %w", err)
		}
	}
	if request.Ask {
		// No cache: a pane changes continuously, so Ask pays an ask runner on
		// every call instead of consulting Summarize's exact-offset cache,
		// which would serve a confidently stale answer about a chat that has
		// moved on.
		answer := headless.Ask(ctx, target, headless.AskOptions{
			Config: machine.Config,
			Engine: request.Engine, Model: request.Model,
		})
		status.Ask = answer.Text
		if answer.Warning != nil && warnings != nil {
			fmt.Fprintf(warnings, "pfm chat status: ask cleanup warning: %v\n", answer.Warning)
		}
	}
	return status, nil
}
