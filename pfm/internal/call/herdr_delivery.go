package call

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/herdr"
)

func (engine *Engine) callHerdr(
	ctx context.Context,
	request Request,
	target Target,
	base Result,
	lock *targetLock,
) (Result, error) {
	if target.SocketPath == "" || target.Pane == "" {
		base.Code = CodeUndelivered
		base.Message = "ABORT: Herdr call requires an explicit socket and pane; nothing was typed"
		return base, nil
	}
	id, err := pfmengine.Parse(target.Engine)
	if err != nil {
		// An engine this binary cannot name takes the engine-neutral raw
		// guards, as the tmux path does, never the native prompt.
		return engine.callHerdrRaw(ctx, request, target, base, lock, pfmengine.ID(target.Engine))
	}
	if !pfmengine.MustLookup(id).HerdrNativePrompt {
		return engine.callHerdrRaw(ctx, request, target, base, lock, id)
	}
	target, agent, screen, err := engine.awaitHerdrNative(ctx, target, &base, lock)
	var untracked *herdr.Refusal
	if errors.As(err, &untracked) && untracked.Code == "agent_not_found" {
		// Herdr tracks no agent in this pane: the raw path's composer guard
		// still protects it.
		return engine.callHerdrRaw(ctx, request, target, base, lock, id)
	}
	if errors.Is(err, errHerdrStatusUnrecognized) {
		// Herdr reports a state pfm cannot read: the raw composer guard decides.
		return engine.callHerdrRaw(ctx, request, target, base, lock, id)
	}
	if err != nil {
		var unsent *herdr.InputNotSentError
		if errors.As(err, &unsent) {
			base.Status, base.Code = statusUndelivered, CodeUndelivered
			base.Message = fmt.Sprintf("ABORT: Herdr ownership could not be proved; nothing was typed: %v", err)
			return base, nil
		}
		if errors.Is(err, ErrStartupSplash) {
			if agent.Agent.Status != herdrUnknown {
				base.Status = statusUndelivered
			}
			base.Code = CodeUndelivered
			base.Message = fmt.Sprintf(
				"ABORT: native startup is unknown or has no composer; nothing was typed: %v",
				err,
			)
			return base, nil
		}
		return base, err
	}
	base.SocketPath, base.Pane = target.SocketPath, target.Pane
	if base.Code != 0 {
		return base, nil
	}
	switch agent.Agent.Status {
	case herdrWorking:
		if request.RequireIdle {
			base.Busy, base.Code = true, CodeBusy
			base.Message = "native agent is working; idle-only retry typed nothing"
			return base, nil
		}
		// agent.prompt admits idle agents only; a working agent owns a safe
		// composer queue, which only an explicit force_now may interrupt.
		base.Busy = true
		return engine.callHerdrRaw(ctx, request, target, base, lock, id)
	case herdrBlocked:
		base.Code = CodeUndelivered
		base.Message = "ABORT: target pane is blocked; nothing was typed"
		return base, nil
	}
	if IsFooterBusy(id, screen) {
		base.Busy = true
		return engine.callHerdrRaw(ctx, request, target, base, lock, id)
	}
	empty, err := herdrComposerEmpty(ctx, target, id, screen)
	if err != nil || !empty {
		base.Status, base.Code = statusUndelivered, CodeUndelivered
		base.Message = "ABORT: native composer is not empty and ready; nothing was typed, existing draft/menu preserved"
		if err != nil {
			base.Message = fmt.Sprintf(
				"ABORT: native composer styling could not be checked; nothing was typed: %v",
				err,
			)
		}
		return base, nil
	}
	prepared, err := engine.prepareLiveMessage(ctx, target, request.Message, false)
	if err != nil {
		base.Code = CodeUndelivered
		base.Message = fmt.Sprintf("prepare Herdr call: %v", err)
		return base, nil
	}
	base.Unsigned = prepared.Unsigned
	base.AutoFilePath = prepared.AutoFilePath
	target, err = ProveHerdrTarget(ctx, target)
	if err != nil {
		base.Status, base.Code = statusUndelivered, CodeUndelivered
		base.Message = fmt.Sprintf("ABORT: Herdr ownership could not be proved; nothing was typed: %v", err)
		return base, nil
	}
	base.SocketPath, base.Pane = target.SocketPath, target.Pane
	result, err := herdr.SeatRequest(ctx, target.SocketPath, "agent.prompt", struct {
		Target string `json:"target"`
		Text   string `json:"text"`
	}{target.Pane, prepared.Message})
	// Once prompt was attempted, neither a timeout nor a malformed response may
	// authorize a retry: the producer may already have submitted the message.
	base.Typed = true
	if err != nil {
		base.Typed = !herdrInputUnsent(err)
		base.Status = statusTypedUnconfirmed
		if !base.Typed {
			base.Status = statusUndelivered
		}
		base.Code = CodeUndelivered
		base.Message = fmt.Sprintf("herdr agent.prompt for %q unconfirmed: %v", target.Pane, err)
		if !base.Typed {
			base.Message = fmt.Sprintf(
				"herdr agent.prompt for %q refused before input; nothing was typed: %v",
				target.Pane,
				err,
			)
		}
		return base, nil
	}
	prompted, err := decodeHerdrAgent(result, "agent_prompted", target)
	if err != nil && !errors.Is(err, errHerdrStatusUnrecognized) {
		base.Status = statusTypedUnconfirmed
		base.Code = CodeUndelivered
		base.Message = err.Error()
		return base, nil
	}
	if prompted.Agent.Terminal == "" {
		// The acknowledgement may omit its terminal: the agent.get read just
		// before the prompt already proved this pane's terminal.
		prompted.Agent.Terminal = agent.Agent.Terminal
	}
	// A syntactically valid acknowledgement can still carry the old idle
	// snapshot. Only this agent working, or a new completion event, proves
	// that a turn started; idle state-change sequence alone is not a turn.
	boundary := agent.Agent.StateChangeSeq
	if agent.Agent.CompletionSeq != nil && *agent.Agent.CompletionSeq > boundary {
		boundary = *agent.Agent.CompletionSeq
	}
	started := prompted.Agent.Status == herdrWorking ||
		prompted.Agent.CompletionSeq != nil && *prompted.Agent.CompletionSeq > boundary
	turn := &herdrTurn{
		SocketPath: target.SocketPath, Pane: target.Pane,
		StateChangeSeq: prompted.Agent.StateChangeSeq, CompletionSeq: prompted.Agent.CompletionSeq,
		Terminal: prompted.Agent.Terminal, AgentSession: prompted.Agent.AgentSession,
	}
	base.Status = statusDelivered
	base.Message = fmt.Sprintf("called LIVE into %q — Herdr agent_prompted", target.Pane)
	if !started {
		if proofErr := engine.confirmHerdrTurn(ctx, target, prompted, boundary, lock); proofErr != nil {
			base.Status = StatusDeliveredUnproven
			base.Message += fmt.Sprintf(" — acknowledged input but proved no started turn: %v", proofErr)
		} else {
			turn.SawWorking = true
			base.Message += " — Herdr turn confirmed"
		}
	}
	for _, warning := range prepared.Warnings {
		base.Message += " — WARNING: " + warning
	}
	if len(request.Then) > 0 {
		lock.release()
		if engine.armSteers(ctx, request, target, &base, turn) {
			base.Message += fmt.Sprintf(" — %d then steer(s) queued (log: %s)", base.Steers, base.SteerLog)
		}
	}
	return base, nil
}

// turnLook is the longest wait between two looks of confirmHerdrTurn: a started
// turn shows as soon as its hook ran.
const turnLook = 50 * time.Millisecond

// confirmHerdrTurn observes the acknowledged agent without submitting again.
// Hook publication can lag agent.prompt's snapshot; idle sequence changes alone
// still cannot prove a turn. The existing proof-settle budget bounds the poll:
// no read starts past it, and each read keeps its own bound (Herdr's I/O
// timeout, the store's busy timeout), so a loaded machine's slow read finishes
// and is judged instead of being cut off mid-open.
func (engine *Engine) confirmHerdrTurn(
	ctx context.Context, target Target, prompted herdrAgentResult, boundary uint64, lock *targetLock,
) error {
	deadline := engine.options.Clock.Now().Add(engine.options.ProofSettle)
	for {
		if !engine.options.Clock.Now().Before(deadline) {
			return fmt.Errorf("no started turn within %s", engine.options.ProofSettle)
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("confirm Herdr turn for %s: %w", target.Pane, err)
		}
		proved, err := ProveHerdrTarget(ctx, target)
		if err != nil {
			return fmt.Errorf("confirm Herdr turn ownership for %s: %w", target.Pane, err)
		}
		if proved.Pane != target.Pane || proved.SocketPath != target.SocketPath {
			return fmt.Errorf("confirm Herdr turn for %s: acknowledged pane changed", target.Pane)
		}
		body, err := herdr.SeatRequest(ctx, target.SocketPath, "agent.get", map[string]string{"target": target.Pane})
		if err != nil {
			return fmt.Errorf("confirm Herdr turn read for %s: %w", target.Pane, err)
		}
		observed, err := decodeHerdrAgent(body, "agent_info", target)
		if err != nil && !errors.Is(err, errHerdrStatusUnrecognized) {
			return fmt.Errorf("confirm Herdr turn for %s: %w", target.Pane, err)
		}
		if observed.Agent.Terminal != prompted.Agent.Terminal ||
			!sameHerdrSession(prompted.Agent.AgentSession, observed.Agent.AgentSession) {
			return fmt.Errorf("confirm Herdr turn for %s: agent identity changed", target.Pane)
		}
		if observed.Agent.Status == herdrBlocked || observed.Agent.Status == herdrUnknown {
			return fmt.Errorf("confirm Herdr turn for %s: agent is %s", target.Pane, observed.Agent.Status)
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("confirm Herdr turn for %s: %w", target.Pane, err)
		}
		if observed.Agent.Status == herdrWorking && observed.Agent.StateChangeSeq > boundary ||
			observed.Agent.CompletionSeq != nil && *observed.Agent.CompletionSeq > boundary {
			return nil
		}
		if err := lock.beat(); err != nil {
			return fmt.Errorf("hold Herdr turn proof lock for %s: %w", target.Pane, err)
		}
		pause := min(engine.options.Poll, turnLook, deadline.Sub(engine.options.Clock.Now()))
		if err := engine.options.Clock.Sleep(ctx, pause); err != nil {
			return fmt.Errorf("no started turn within %s: %w", engine.options.ProofSettle, err)
		}
	}
}

// holdsProbe reports whether held, an OpenCode box's text, still carries a
// piece of the sent message.
func holdsProbe(held string, probes []string) bool {
	return slices.ContainsFunc(probes, func(probe string) bool { return strings.Contains(held, probe) })
}

func (engine *Engine) callHerdrRaw(
	ctx context.Context,
	request Request,
	target Target,
	base Result,
	lock *targetLock,
	id pfmengine.ID,
) (Result, error) {
	before, err := herdrRawCapture(ctx, target, "")
	if err != nil {
		base.Code, base.Message = CodeUndelivered, fmt.Sprintf(
			"ABORT: Herdr composer could not be checked; nothing was typed: %v",
			err,
		)
		return base, nil
	}
	base.Busy = base.Busy || IsFooterBusy(id, before)
	busy := base.Busy
	if request.RequireIdle && busy {
		base.Code, base.Message = CodeBusy, "target is busy; idle-only retry typed nothing"
		return base, nil
	}
	for attempt := 0; ; attempt++ {
		// Check before Escape as well as after each redraw: force_now must
		// never discard or type over an existing draft, menu or blocked UI.
		empty, checkErr := herdrComposerEmpty(ctx, target, id, before)
		if checkErr != nil || !empty {
			base.Status, base.Code = statusUndelivered, CodeUndelivered
			base.Message = "ABORT: Herdr composer is not empty and ready; nothing was typed, existing draft/menu preserved"
			if id == pfmengine.OpenCode {
				base.Message = openCodeRefusal(before)
			}
			if checkErr != nil {
				base.Message = fmt.Sprintf(
					"ABORT: Herdr composer styling could not be checked; nothing was typed: %v",
					checkErr,
				)
			}
			return base, nil
		}
		if !request.ForceNow || !busy || attempt >= engine.options.InterruptTries {
			break
		}
		if err := lock.beat(); err != nil {
			return lockLost(base, target.Pane, err), nil
		}
		if err := engine.SendKey(ctx, target, "Escape"); err != nil {
			base.Status, base.Code = statusUndelivered, CodeUndelivered
			base.Message = fmt.Sprintf("ABORT: Herdr interrupt unconfirmed; nothing was typed: %v", err)
			return base, nil
		}
		base.Interrupted = true
		engine.sleepContext(ctx, engine.options.Poll)
		before, err = herdrRawCapture(ctx, target, "")
		if err != nil {
			base.Status, base.Code = statusUndelivered, CodeUndelivered
			base.Message = fmt.Sprintf("ABORT: Herdr capture failed while interrupting; nothing was typed: %v", err)
			return base, nil
		}
		busy = IsFooterBusy(id, before)
	}
	prepared, err := engine.prepareLiveMessage(ctx, target, request.Message, false)
	if err != nil {
		base.Code, base.Message = CodeUndelivered, fmt.Sprintf("prepare Herdr call: %v", err)
		return base, nil
	}
	base.Unsigned, base.AutoFilePath = prepared.Unsigned, prepared.AutoFilePath
	var stored int
	if id == pfmengine.OpenCode {
		// The proof is the last read before the send: a window the user switches
		// after it is all that can still take the text.
		if stored, err = openCodeStored(ctx, target, prepared.Message); err == nil {
			target, err = proveOpenCodeSession(ctx, target)
		}
		if err != nil {
			base.Status, base.Code = statusUndelivered, CodeUndelivered
			base.Message = fmt.Sprintf("ABORT: %v; nothing was typed", err)
			return base, nil
		}
	}
	// A failed acknowledgement cannot prove the bytes were not admitted. Never
	// retry the paste: it could already be waiting in the recipient's composer.
	base.Typed = true
	sent, err := herdrSendText(ctx, target, prepared.Message, "pane.send_input")
	if err != nil {
		base.Typed = !herdrInputUnsent(err)
		base.Status, base.Code, base.Message = statusTypedUnconfirmed, CodeUndelivered, fmt.Sprintf(
			"Herdr raw paste unconfirmed: %v",
			err,
		)
		if !base.Typed {
			base.Status = statusUndelivered
			base.Message = fmt.Sprintf("Herdr raw input refused before input; nothing was typed: %v", err)
		}
		return base, nil
	}
	target = sent
	base.SocketPath, base.Pane = target.SocketPath, target.Pane
	prefix := headRunes(normalizeSpace(prepared.Message), 24)
	probes := openCodeProbes(prepared.Message, request.Message)
	read := func(ctx context.Context) (string, error) { return herdrRawCapture(ctx, target, "") }
	taken := func(screen string) bool {
		if id == pfmengine.OpenCode {
			held := normalizeSpace(composerLastLine(screen))
			return !HasPastePlaceholder(held) && !holdsProbe(held, probes) &&
				openCodeLanded(before, screen, probes, !busy) && (!busy || openCodeQueued(screen, probes))
		}
		return TurnTaken(id, before, screen, prepared.Message, busy, request.FileBacked)
	}
	for attempt := 1; attempt <= engine.options.EnterTries; attempt++ {
		if err := ctx.Err(); err != nil {
			base.Status, base.Code, base.Message = statusTypedUnconfirmed, CodeUndelivered, fmt.Sprintf(
				"Herdr raw submit cancelled: %v",
				err,
			)
			return base, nil
		}
		if err := lock.beat(); err != nil {
			return lockLost(base, target.Pane, err), nil
		}
		base.SubmitRetries = attempt
		if err := engine.SendKey(ctx, target, "Enter"); err != nil {
			base.Status, base.Code, base.Message = statusTypedUnconfirmed, CodeUndelivered, fmt.Sprintf(
				"Herdr raw Enter unconfirmed: %v",
				err,
			)
			return base, nil
		}
		after, _, err := engine.settleTurn(ctx, engine.options.EnterSettle, read, taken)
		if err != nil {
			base.Status, base.Code, base.Message = statusTypedUnconfirmed, CodeUndelivered, fmt.Sprintf(
				"Herdr raw confirmation failed: %v",
				err,
			)
			return base, nil
		}
		input := composerLastLine(after)
		if HasPastePlaceholder(input) || (input != "" && strings.Contains(normalizeSpace(input), prefix)) {
			continue
		}
		if id == pfmengine.OpenCode {
			if holdsProbe(normalizeSpace(input), probes) {
				continue
			}
			landed := false
			if after, landed, err = engine.awaitOpenCodeLanded(ctx, target, after, func(screen string) (bool, error) {
				if openCodeLanded(before, screen, probes, !busy) {
					return true, nil
				}
				// A message the window cannot show whole stands in the chat's store.
				now, err := openCodeStored(ctx, target, prepared.Message)
				return now > stored, err
			}); err != nil {
				base.Status, base.Code, base.Message = statusTypedUnconfirmed, CodeUndelivered, fmt.Sprintf(
					"Herdr raw confirmation failed: %v",
					err,
				)
				return base, nil
			}
			if !landed {
				break
			}
			// The transcript holds the message: a prompt that took the box's
			// place since then does not unsend it.
		} else if !ComposerRowShown(after) &&
			!deliveryProven(id, before, after, prepared.Message, false, request.FileBacked) {
			break
		}
		base.Status, base.Code = statusDelivered, 0
		base.Message = fmt.Sprintf("called LIVE into %q — Herdr raw composer confirmed", target.Pane)
		if id == pfmengine.OpenCode && openCodeQueued(after, probes) {
			base.Status = statusQueued
			base.Message = fmt.Sprintf(
				"queued into %q — OpenCode is mid-turn and shows the message QUEUED; "+
					"the model reads it once, when its current step ends",
				target.Pane,
			)
		}
		base.Proof = lastNonEmptyLines(after, engine.options.ProofLines)
		for _, warning := range prepared.Warnings {
			base.Message += " — WARNING: " + warning
		}
		if len(request.Then) > 0 {
			lock.release()
			if engine.armSteers(
				ctx,
				request,
				target,
				&base,
				&herdrTurn{
					SocketPath: target.SocketPath,
					Pane:       target.Pane,
					ChatID:     target.ID,
					Raw:        true,
					SawWorking: IsFooterBusy(id, after),
				},
			) {
				base.Message += fmt.Sprintf(" — %d then steer(s) queued (log: %s)", base.Steers, base.SteerLog)
			}
		}
		return base, nil
	}
	base.Status, base.Code, base.Message = statusTypedUnconfirmed, CodeUndelivered, "typed Herdr raw text but could not confirm submission; do not retry blindly"
	return base, nil
}
