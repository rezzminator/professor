package transcript

import (
	"bytes"
	"encoding/json"

	"github.com/rezzminator/professor/pfm/internal/pyvalue"
)

// omp keeps a chat as one JSONL file under its agent directory,
// {root}/sessions/{encoded cwd}/{timestamp}_{session id}.jsonl: a title slot
// rewritten in place, the session header, then entries that form a tree by
// parentId. The directory named as the file without .jsonl holds the chat's
// artifacts, its sub-agents' session files among them.

// The omp record types a reader branches on.
const (
	OMPTitle          = "title"
	OMPSession        = "session"
	OMPMessageEntry   = "message"
	OMPModelUsage     = "model_usage"
	OMPModelChange    = "model_change"
	OMPThinkingChange = "thinking_level_change"
	OMPCompaction     = "compaction"
	OMPSessionInit    = "session_init"
)

// The roles and block types of an omp message that Claude spells otherwise.
const (
	OMPToolResult     = "toolResult"
	OMPBashExecution  = "bashExecution"
	OMPToolCallBlock  = "toolCall"
	OMPForkedByTask   = "task"
	OMPAttributeAgent = "agent"
)

// The reasons an omp assistant message stopped for.
const (
	OMPStopFinal   = "stop"
	OMPStopLength  = "length"
	OMPStopToolUse = "toolUse"
	OMPStopError   = "error"
	OMPStopAborted = "aborted"
)

// OMPUsage is the usage of one omp model call. Input excludes both cache
// counts and Output includes ReasoningTokens.
type OMPUsage struct {
	Input           int64 `json:"input"`
	Output          int64 `json:"output"`
	CacheRead       int64 `json:"cacheRead"`
	CacheWrite      int64 `json:"cacheWrite"`
	ReasoningTokens int64 `json:"reasoningTokens"`
	// CacheTTL splits CacheWrite by lifetime; nil when the provider named none.
	CacheTTL *struct {
		Ephemeral1h int64 `json:"ephemeral1h"`
	} `json:"cttl"`
	// Cost is omp's own price for the call; nil when it recorded none.
	Cost *struct {
		Total *float64 `json:"total"`
	} `json:"cost"`
}

// Context is the call's prompt tokens: uncached input, cache read and write.
func (usage *OMPUsage) Context() int64 { return usage.Input + usage.CacheRead + usage.CacheWrite }

// OMPRecord is one line of an omp session file, the one decoding of it every
// reader shares: the members of every record type side by side, a member of
// another type than its field's reading as absent.
type OMPRecord struct {
	Type      string  `json:"type"`
	ID        string  `json:"id"`
	ParentID  *string `json:"parentId"`
	Timestamp string  `json:"timestamp"`
	// ActiveLeafID, when present, is the leaf a side record left in place (null: before the first entry).
	ActiveLeafID json.RawMessage `json:"activeLeafId"`

	// title, session
	Title         string `json:"title"`
	CWD           string `json:"cwd"`
	ParentSession string `json:"parentSession"`
	ForkTrigger   string `json:"forkTrigger"`
	Source        string `json:"source"`      // the slot's title: "auto" or "user"
	TitleSource   string `json:"titleSource"` // the header's

	Message json.RawMessage `json:"message"`

	// model_usage; Model is model_change's too
	Purpose  string    `json:"purpose"`
	Provider string    `json:"provider"`
	Model    string    `json:"model"`
	Usage    *OMPUsage `json:"usage"`

	// model_change, thinking_level_change, mode_change
	Role     string `json:"role"`
	Fallback *struct {
		From   string `json:"from"`
		Reason string `json:"reason"`
	} `json:"fallback"`
	ThinkingLevel string `json:"thinkingLevel"`
	Configured    string `json:"configured"`
	Mode          string `json:"mode"`

	// compaction, branch_summary
	Summary      string `json:"summary"`
	TokensBefore int64  `json:"tokensBefore"`
	TokensAfter  int64  `json:"tokensAfter"`

	// custom, custom_message
	CustomType  string          `json:"customType"`
	Content     json.RawMessage `json:"content"`
	Display     bool            `json:"display"`
	Attribution string          `json:"attribution"`

	// session_init
	Agent string `json:"agent"`
}

// OMPMessage is a message entry's message.
type OMPMessage struct {
	Role         string          `json:"role"`
	Content      json.RawMessage `json:"content"`
	Attribution  string          `json:"attribution"`
	Provider     string          `json:"provider"`
	Model        string          `json:"model"`
	Usage        *OMPUsage       `json:"usage"`
	StopReason   string          `json:"stopReason"`
	ErrorMessage string          `json:"errorMessage"`
	// toolResult
	ToolCallID string `json:"toolCallId"`
	ToolName   string `json:"toolName"`
	IsError    bool   `json:"isError"`
	// bashExecution, pythonExecution
	Command  string `json:"command"`
	Code     string `json:"code"`
	Output   string `json:"output"`
	ExitCode *int   `json:"exitCode"`
	// fileMention
	Files []struct {
		Path string `json:"path"`
	} `json:"files"`
}

// OMPBlock is one content block of an omp message.
type OMPBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// DecodeOMPRecord decodes one line; ok is false for a line that is no JSON object.
func DecodeOMPRecord(line []byte) (record OMPRecord, ok bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] != '{' || DecodeTolerant(line, &record) != nil {
		return OMPRecord{}, false
	}
	return record, true
}

// IsOMPLine reports a line only an omp session file holds: its title slot, its
// header, or a tree entry.
func IsOMPLine(line []byte) bool {
	record, ok := DecodeOMPRecord(line)
	switch {
	case !ok:
		return false
	case record.Type == OMPTitle:
		return bytes.Contains(line, []byte(`"updatedAt"`))
	case record.Type == OMPSession:
		return record.ID != "" && record.CWD != ""
	}
	return record.ID != "" && bytes.Contains(line, []byte(`"parentId"`))
}

// DecodeMessage decodes a message entry's message; nil when it holds none.
func (record *OMPRecord) DecodeMessage() *OMPMessage {
	raw := bytes.TrimSpace(record.Message)
	var message OMPMessage
	if len(raw) == 0 || raw[0] != '{' || DecodeTolerant(raw, &message) != nil {
		return nil
	}
	return &message
}

// Blocks is the message's content block by block, a string as one text block.
func (message *OMPMessage) Blocks() []OMPBlock {
	if text, ok := pyvalue.String(message.Content); ok {
		return []OMPBlock{{Type: TextBlock, Text: text}}
	}
	var elements []json.RawMessage
	if json.Unmarshal(message.Content, &elements) != nil {
		return nil
	}
	blocks := make([]OMPBlock, len(elements))
	for at, element := range elements {
		_ = DecodeTolerant(element, &blocks[at]) // an element that is no object stays a block of no type
	}
	return blocks
}
