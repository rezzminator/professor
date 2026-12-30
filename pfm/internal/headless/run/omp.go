package run

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// An omp run is `omp -p --mode json`, the prompt on stdin: a session header line, then its events, one JSON
// object per line. omp keeps its own context, so a control of pfm's that would change it is refused, never dropped.

// checkOMP refuses what an omp run cannot carry.
func checkOMP(request Request) error {
	var refused []string
	for _, control := range []struct {
		asked bool
		name  string
	}{
		{request.Sealed, "--sealed"},
		{request.SystemPrompt != nil, "--system"},
		{request.Schema != nil, "--schema"},
		{request.Tools != nil, "--tools"},
		{request.SettingsSources != nil, "--setting-sources"},
		{request.StrictMCP, "--strict-mcp-config"},
	} {
		if control.asked {
			refused = append(refused, control.name)
		}
	}
	if len(refused) != 0 {
		return fmt.Errorf("%w; drop %s", action.ErrOMPOwnContext, strings.Join(refused, ", "))
	}
	if slices.Contains(request.Args, "--") {
		return errors.New("an omp run takes its prompt from --prompt, --prompt-file or stdin, not after --")
	}
	if err := action.CheckOMPArgs(request.Args); err != nil {
		return err
	}
	_, err := action.OMPEffort(request.Effort)
	return err
}

func ompArguments(request Request) ([]string, error) {
	args := []string{"-p"}
	if !request.Native {
		args = append(args, "--mode", "json")
	}
	if request.Model != "" {
		args = append(args, "--model", request.Model)
	}
	effort, err := action.OMPEffort(request.Effort)
	if err != nil {
		return nil, err
	}
	if effort != "" {
		args = append(args, action.OMPThinkingFlag, effort)
	}
	if request.NoSessionPersistence {
		args = append(args, "--no-session")
	}
	return args, nil
}

// ompEvent is the part of an omp event line pfm reads; the session header is one too.
type ompEvent struct {
	Type       string          `json:"type"`
	ID         string          `json:"id"`
	Message    json.RawMessage `json:"message"`
	IsTerminal *bool           `json:"isTerminal"`
}

// parseOMPJSONL reads a run's session, answer, usage, cost and error. The answer is the text of the last
// assistant message; a message that failed and was retried counts for its tokens and cost, never as the end.
func parseOMPJSONL(result *Result) error {
	var usage TokenUsage
	var cost float64
	metered, priced, ended := false, true, false
	failure := ""
	result.Answer = ""
	for number, line := range strings.Split(result.Stdout, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var event ompEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			result.noteUnreadable(fmt.Sprintf("omp event %d", number+1), err)
			continue
		}
		switch event.Type {
		case transcript.OMPSession:
			result.SessionID = event.ID
		case "agent_start":
			ended = false
		case "agent_end":
			ended = event.IsTerminal == nil || *event.IsTerminal
		case "message_end":
			var message transcript.OMPMessage
			if err := json.Unmarshal(event.Message, &message); err != nil {
				result.noteUnreadable(fmt.Sprintf("omp message in event %d", number+1), err)
				continue
			}
			if message.Role != transcript.RoleAssistant {
				continue
			}
			if message.Provider != "" && message.Model != "" {
				result.Model = message.Provider + "/" + message.Model
			}
			if spent := message.Usage; spent != nil {
				metered = true
				usage.Input += int(spent.Input)
				usage.CachedInput += int(spent.CacheRead)
				usage.CacheCreation += int(spent.CacheWrite)
				usage.Output += int(spent.Output)
				if spent.Cost != nil && spent.Cost.Total != nil {
					cost += *spent.Cost.Total
				} else {
					priced = false
				}
			}
			var text strings.Builder
			for _, block := range message.Blocks() {
				if block.Type == transcript.TextBlock {
					text.WriteString(block.Text)
				}
			}
			result.Answer, failure = text.String(), ""
			if message.StopReason == transcript.OMPStopError || message.StopReason == transcript.OMPStopAborted {
				failure = message.ErrorMessage
				if failure == "" {
					failure = "the turn stopped: " + message.StopReason
				}
			}
		}
	}
	if metered {
		result.Usage = &usage
		if priced {
			result.TotalCostUSD = &cost
		}
	}
	switch {
	case failure != "":
		return fmt.Errorf("omp ended its turn on an error: %s", failure)
	case !ended:
		return errors.New("missing terminal agent_end event in headless output from omp")
	}
	return nil
}
