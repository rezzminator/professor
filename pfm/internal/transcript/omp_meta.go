package transcript

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/rezzminator/professor/pfm/internal/naming"
)

// OMPTier is the model ("provider/model") and effort omp restores the session
// at path with, by its own rule over the active branch: the newest model_change
// of the default role, else the newest assistant message's model, since a
// fallback or temporary model is not restored; the newest effort as the user
// chose it ("auto" stays "auto"). Each is "" when the file states none.
func OMPTier(path string) (model, effort string, err error) {
	type mark struct{ chosen, answered, effort string }
	marks, err := activeOMP(context.Background(), path, func(record *OMPRecord) (found mark, ok bool) {
		switch record.Type {
		case OMPModelChange:
			if record.Role == "" || record.Role == "default" {
				found.chosen = record.Model
			}
		case OMPThinkingChange:
			found.effort = cmp.Or(record.Configured, record.ThinkingLevel, "off")
		case OMPMessageEntry:
			if message := record.DecodeMessage(); message != nil && message.Role == RoleAssistant &&
				message.Provider != "" && message.Model != "" {
				found.answered = message.Provider + "/" + message.Model
			}
		}
		return found, found != mark{}
	})
	if err != nil {
		return "", "", fmt.Errorf("read the model and effort of omp session %s: %w", path, err)
	}
	answered := ""
	for _, found := range marks {
		model, answered = cmp.Or(found.chosen, model), cmp.Or(found.answered, answered)
		effort = cmp.Or(found.effort, effort)
	}
	return cmp.Or(model, answered), effort, nil
}

// applyOMPMeta folds one omp record into the run's facts, in file order.
// shortcut: a record of a branch left behind (/tree, in the same file) still
// counts here; the file's newest record is nearly always the active branch's.
func applyOMPMeta(meta *Meta, state *metaScanState, line []byte) {
	record, ok := DecodeOMPRecord(line)
	if !ok || record.Side() {
		return
	}
	at := int64(0)
	if stamp, ok := ParseTimestamp(record.Timestamp, time.UTC); ok {
		at = stamp.UnixNano()
	}
	if record.Type == OMPCompaction {
		if state.claudeUsageSeen {
			meta.CompactedAfterUsage, meta.PostCompactTokens = true, record.TokensAfter
		}
		return
	}
	if record.Type != OMPMessageEntry {
		return
	}
	message := record.DecodeMessage()
	if message == nil {
		return
	}
	switch message.Role {
	case RoleUser:
		prompt := FlattenPromptText(message.Content)
		if message.Attribution != OMPAttributeAgent && prompt != "" && !naming.IsJunkPrompt(prompt) {
			meta.HumanPrompts++
		}
		meta.markOMPTurn(at, meta.TurnClosed || meta.TurnStartUnixNS == 0, false)
	case OMPToolResult:
		meta.markOMPTurn(at, false, false)
	case RoleAssistant:
		if message.Model != "" {
			meta.Model = message.Model
		}
		if usage := message.Usage; usage != nil && usage.Context() > 0 {
			meta.ContextTokens, meta.ContextKnown = usage.Context(), true
			meta.CompactedAfterUsage, meta.PostCompactTokens = false, 0
			state.claudeUsageSeen = true
		}
		meta.markOMPTurn(at, false, message.StopReason != OMPStopToolUse)
	}
}

// markOMPTurn folds one turn row at at (0: unstamped, no row of a turn's time).
func (meta *Meta) markOMPTurn(at int64, opens, closes bool) {
	if at == 0 {
		return
	}
	meta.LastTurnUnixNS = max(meta.LastTurnUnixNS, at)
	if opens || meta.TurnStartUnixNS == 0 || meta.TurnClosed {
		meta.TurnStartUnixNS = at
	}
	meta.TurnClosed = closes
}
