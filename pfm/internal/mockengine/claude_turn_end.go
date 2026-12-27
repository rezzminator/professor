package mockengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// claudeInterruptText is the user record Claude Code writes when Escape cuts a
// turn short; it fires no hook for it, so the record is the only sign pfm's
// transcript watch reads (internal/transcript ClaudeInterruptMarker).
const claudeInterruptText = "[Request interrupted by user]"

// claudeSyntheticModel is the model Claude Code names on the reply it writes
// itself for a turn the model server refused.
const claudeSyntheticModel = "<synthetic>"

// Defaults of an api_error step that leaves its text and kind empty.
const (
	defaultAPIErrorText = `API Error: 500 {"type":"error","error":{"type":"api_error","message":"Internal server error"}}`
	defaultAPIErrorKind = "server_error"
)

// interrupt writes the record an Escape mid-turn leaves in the transcript.
func (session *claudeSession) interrupt() error {
	record := session.userRecord("", false)
	record.PromptSource = ""
	record.Message.Content = []contentPart{{Type: blockText, Text: claudeInterruptText}}
	return session.write(record)
}

// apiError writes Claude Code's synthetic reply to a refused turn and returns
// the text its pane shows. Claude fires StopFailure for it, no Stop.
func (session *claudeSession) apiError(step Step) (string, error) {
	text, kind := step.Reply, step.Error
	if text == "" {
		text = defaultAPIErrorText
	}
	if kind == "" {
		kind = defaultAPIErrorKind
	}
	record := session.assistantRecord([]contentPart{{Type: blockText, Text: text}}, Tokens{}, false)
	record.Message.Model = claudeSyntheticModel
	record.IsAPIErrorMessage, record.Error = true, kind
	if err := session.write(record); err != nil {
		return text, err
	}
	payload := session.payload(hookStopFailure)
	payload.Error, payload.LastAnswer = kind, text
	_, err := session.fire(hookStopFailure, "", payload)
	return text, err
}

// aiTitle writes Claude Code's automatic title record.
func (session *claudeSession) aiTitle(title string) error {
	return session.write(claudeRecord{Type: claudeAITitle, AITitle: title, SessionID: session.sessionID})
}

// claudeAITitle is the record type of Claude Code's automatic title.
const claudeAITitle = "ai-title"

// failTurn plays an api_error step on the pane: busy for the step's time, the
// synthetic reply recorded and shown, the composer back. An engine without
// the beat refuses it by name.
func (loop *paneLoop) failTurn(running *script, step Step, started time.Time) (int, bool) {
	engine, plays := loop.engine.(interface{ apiError(Step) (string, error) })
	if !plays {
		warn(loop.proc.stderr, "%s plays no %s step", loop.proc.engine, StepAPIError)
		return ExitUnpinned, true
	}
	busyMS := *running.BusyMS
	if step.BusyMS != 0 {
		busyMS = step.BusyMS
	}
	if proceed, _ := loop.busy(started, time.Duration(busyMS)*time.Millisecond, ""); !proceed {
		return loop.interrupted()
	}
	text, err := engine.apiError(step)
	if err != nil {
		warn(loop.proc.stderr, "record API error: %v", err)
	}
	loop.screen.footer, loop.proc.unplayed = "", nil
	loop.screen.say("⎿ " + text)
	loop.paint()
	return 0, false
}

// titleTurn plays an ai_title step; an engine without the record refuses it by name.
func (loop *paneLoop) titleTurn(step Step) (int, bool) {
	engine, plays := loop.engine.(interface{ aiTitle(string) error })
	if !plays {
		warn(loop.proc.stderr, "%s plays no %s step", loop.proc.engine, StepAITitle)
		return ExitUnpinned, true
	}
	if err := engine.aiTitle(step.Name); err != nil {
		warn(loop.proc.stderr, "record AI title: %v", err)
	}
	return 0, false
}

// headlessAPIError is `claude -p` on a refused turn: the prompt and the
// synthetic reply recorded, the error text printed (in the envelope with
// is_error under --output-format json), exit 1.
func (session *claudeSession) headlessAPIError(prompt string, step Step) int {
	proc := session.proc
	text := step.Reply
	if text == "" {
		text = defaultAPIErrorText
	}
	if !session.call.noSessionPersistence {
		if err := session.recordAsked(prompt); err != nil {
			warn(proc.stderr, "%v", err)
			return ExitUsage
		}
		if _, err := session.apiError(step); err != nil {
			warn(proc.stderr, "%v", err)
			return ExitUsage
		}
	}
	if session.call.outputFormat != "json" {
		fmt.Fprintln(proc.stdout, text)
		return 1
	}
	encoded, err := json.Marshal(headlessEnvelope{
		Type: "result", Subtype: "success", IsError: true, NumTurns: 1, Result: text, SessionID: session.sessionID,
	})
	if err != nil {
		warn(proc.stderr, "encode envelope: %v", err)
		return ExitUsage
	}
	fmt.Fprintln(proc.stdout, string(encoded))
	return 1
}

// stop fires Stop at the turn's end and keeps the answers; a block's reason joins the transcript and is played next.
func (session *claudeSession) stop() error {
	if session.proc.script.Quiet || len(session.hooks[hookStop]) == 0 {
		return nil
	}
	payload := session.payload(hookStop)
	active := session.proc.stopBlocks > 0
	payload.LastAnswer, payload.StopHookActive = session.answer, &active
	answers, fireErr := session.fire(hookStop, "", payload)
	type recordedAnswer struct {
		ExitCode int        `json:"exit_code"`
		Stderr   string     `json:"stderr,omitempty"`
		Answer   hookAnswer `json:"answer"`
	}
	record := struct {
		Answers []recordedAnswer `json:"answers"`
		Error   string           `json:"error,omitempty"`
	}{}
	for index := range answers {
		record.Answers = append(
			record.Answers,
			recordedAnswer{answers[index].exitCode, answers[index].stderr, answers[index]},
		)
	}
	if fireErr != nil {
		record.Error = fireErr.Error()
	}
	if told := session.proc.goOn(answers); told != "" && !session.call.noSessionPersistence {
		feedback := session.userRecord("Stop hook feedback:\n"+told, true)
		feedback.PromptSource = ""
		fireErr = errors.Join(fireErr, session.write(feedback))
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		return errors.Join(fireErr, fmt.Errorf("encode Stop hook answers: %w", err))
	}
	return errors.Join(fireErr, session.proc.recorder.write("hook-Stop.json", string(encoded)+"\n"))
}
