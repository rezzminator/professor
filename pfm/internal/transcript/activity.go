package transcript

import (
	"bytes"
	"cmp"
	"encoding/json"
	"strings"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// Ages is the whole seconds from now back to the last turn row (idle; the
// file's write where no row is stamped) and to the file's last write (quiet).
func (meta Meta) Ages(now time.Time) (idle, quiet int64) {
	since := func(unixNS int64) int64 {
		if unixNS <= 0 {
			return 0
		}
		return max(0, now.UnixNano()-unixNS) / int64(time.Second)
	}
	return since(cmp.Or(meta.LastTurnUnixNS, meta.ModifiedUnixNS)), since(meta.ModifiedUnixNS)
}

// syntheticModel marks a record the harness wrote itself.
const syntheticModel = "<synthetic>"

type metaRecord struct {
	Type             string `json:"type"`
	Subtype          string `json:"subtype"`
	IsMeta           bool   `json:"isMeta"`
	PromptSource     string `json:"promptSource"`
	IsSidechain      bool   `json:"isSidechain"`
	IsCompactSummary bool   `json:"isCompactSummary"`
	Timestamp        string `json:"timestamp"`
	// RowSource is "hook" on a row a hook wrote; RepeatsCompactSummary marks a
	// compaction's own output row; IsAPIErrorMessage a turn's ending error.
	RowSource             string          `json:"rowSource"`
	RepeatsCompactSummary bool            `json:"repeatsCompactSummary"`
	IsAPIErrorMessage     bool            `json:"isApiErrorMessage"`
	Usage                 json.RawMessage `json:"usage"`
	Message               struct {
		ID         string          `json:"id"`
		Model      string          `json:"model"`
		StopReason string          `json:"stop_reason"`
		Content    json.RawMessage `json:"content"`
		Usage      json.RawMessage `json:"usage"`
	} `json:"message"`
	CompactMetadata struct {
		PostTokens int64 `json:"postTokens"`
	} `json:"compactMetadata"`
	Payload struct {
		Type      string `json:"type"`
		Model     string `json:"model"`
		Role      string `json:"role"`
		Timestamp string `json:"timestamp"`
		Info      *struct {
			LastTokenUsage *struct {
				TotalTokens *int64 `json:"total_tokens"`
			} `json:"last_token_usage"`
			ModelContextWindow int64 `json:"model_context_window"`
		} `json:"info"`
	} `json:"payload"`
}

// turnAt is the time of parsed when it is a row of a turn of the chat itself;
// ok is false for bookkeeping, meta, sidechain, compaction and hook rows, and
// for a row that states no timestamp.
func turnAt(parsed *metaRecord, engine string) (int64, bool) {
	stamp := parsed.Timestamp
	if engine == string(pfmengine.Codex) {
		if !codexTurnRow(parsed) {
			return 0, false
		}
		if stamp == "" {
			stamp = parsed.Payload.Timestamp
		}
	} else if !claudeTurnRow(parsed) {
		return 0, false
	}
	at, ok := ParseTimestamp(stamp, time.UTC)
	if !ok {
		return 0, false
	}
	return at.UnixNano(), true
}

// CompactionPluginText is a compaction plugin's row, unmarked in older releases.
func CompactionPluginText(text string) bool {
	return strings.HasPrefix(text, "[handoff-compaction: ") || strings.HasPrefix(text, "[forward-compaction: ")
}

func claudeTurnRow(parsed *metaRecord) bool {
	if parsed.IsSidechain || parsed.IsMeta || parsed.IsCompactSummary || parsed.RepeatsCompactSummary ||
		parsed.RowSource == "hook" || CompactionPluginText(FlattenPromptText(parsed.Message.Content)) {
		return false
	}
	switch parsed.Type {
	case RoleUser:
		// A slash command and its output are no turn (/reload-plugins, /compact):
		// a command the model answers counts by its answer.
		prompt := FlattenPromptText(parsed.Message.Content)
		return !strings.HasPrefix(prompt, "<command-name>") &&
			!strings.HasPrefix(prompt, "<command-message>") &&
			!strings.HasPrefix(prompt, "<local-command-std")
	case RoleAssistant:
		// A turn a hook answered carries a msg_hook_ id. A synthetic record is
		// the harness's own ("No response requested." on a reopen), except the
		// API error that ended a turn.
		return !strings.HasPrefix(parsed.Message.ID, "msg_hook_") &&
			(parsed.Message.Model != syntheticModel || parsed.IsAPIErrorMessage)
	}
	return false
}

// codexTurnRow is a turn record or something the model or its human did; a
// response_item with the user role is skipped, as Codex injects context there.
func codexTurnRow(parsed *metaRecord) bool {
	switch parsed.Payload.Type {
	case codexTaskStartedType, codexTaskCompleteType, codexTurnAbortedType, codexUserMessageType,
		"function_call", "function_call_output", "custom_tool_call", "custom_tool_call_output":
		return true
	case "message":
		return parsed.Payload.Role == RoleAssistant
	}
	return parsed.Type == codexUserMessageType
}

// turnMark is what one row does to the chat's turn.
type turnMark int

const (
	turnNone   turnMark = iota // no turn row
	turnRow                    // part of a turn
	turnPrompt                 // opens a turn, whatever came before
	turnClose                  // ends it
	turnResume                 // a Stop hook keeping an ended one going
)

func markTurn(parsed *metaRecord, engine string) (mark turnMark, at int64) {
	codex := engine == string(pfmengine.Codex)
	if !codex && !parsed.IsSidechain && parsed.RowSource == "hook" && parsed.Type == RoleUser &&
		strings.HasPrefix(FlattenPromptText(parsed.Message.Content), "Stop hook feedback") {
		return turnResume, 0
	}
	at, ok := turnAt(parsed, engine)
	switch {
	case !ok:
		return turnNone, 0
	case codex:
		switch parsed.Payload.Type {
		case codexTaskStartedType:
			return turnPrompt, at
		case codexTaskCompleteType, codexTurnAbortedType:
			return turnClose, at
		}
	case parsed.Type == RoleAssistant:
		if reason := parsed.Message.StopReason; reason == "end_turn" || reason == "stop_sequence" ||
			parsed.IsAPIErrorMessage {
			return turnClose, at
		}
	case strings.HasPrefix(FlattenPromptText(parsed.Message.Content), "[Request interrupted"):
		return turnClose, at
	case parsed.PromptSource != "queued" && !bytes.Contains(parsed.Message.Content, []byte(`"tool_result"`)):
		return turnPrompt, at
	}
	return turnRow, at
}

// foldTurn folds one row into LastTurnUnixNS and TurnStartUnixNS. A closing
// row repeated under one message id (a row per content block) opens nothing.
func (meta *Meta) foldTurn(parsed *metaRecord, engine string) {
	mark, at := markTurn(parsed, engine)
	switch mark {
	case turnNone:
		return
	case turnResume:
		meta.TurnClosed = false
		return
	}
	meta.LastTurnUnixNS = max(meta.LastTurnUnixNS, at)
	again := mark == turnClose && parsed.Message.ID != "" && parsed.Message.ID == meta.TurnClosedBy
	if mark == turnPrompt || meta.TurnStartUnixNS == 0 || (meta.TurnClosed && !again) {
		meta.TurnStartUnixNS = at
	}
	meta.TurnClosed = mark == turnClose
	if meta.TurnClosed {
		meta.TurnClosedBy = parsed.Message.ID
	}
}

// OpenTurnStart is when the turn the transcript leaves open began (RFC3339,
// UTC); "" when its newest turn ended or no turn row is stamped.
func (meta Meta) OpenTurnStart() string {
	if meta.TurnClosed || meta.TurnStartUnixNS == 0 {
		return ""
	}
	return time.Unix(0, meta.TurnStartUnixNS).UTC().Format(time.RFC3339)
}
