package index

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/store"
	claudetranscript "github.com/rezzminator/professor/pfm/internal/transcript"
)

type claudeRecord struct {
	Type             string `json:"type"`
	CWD              string `json:"cwd"`
	CustomTitle      string `json:"customTitle"`
	AgentName        string `json:"agentName"`
	AITitle          string `json:"aiTitle"`
	Entrypoint       string `json:"entrypoint"`
	PromptSource     string `json:"promptSource"`
	IsCompactSummary bool   `json:"isCompactSummary"`
	IsMeta           bool   `json:"isMeta"`
	RowSource        string `json:"rowSource"`
	Origin           struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	Timestamp string `json:"timestamp"`
	// ContinuedIn is set on the `continued-in` record Claude Code appends to
	// a session it moved into a background job under a new session id.
	ContinuedIn string `json:"continuedInSessionId"`
	Message     struct {
		Content borrowedRawMessage `json:"content"`
	} `json:"message"`
}

// borrowedRawMessage is consumed before json.Unmarshal returns control to
// transcript.ReadLines' caller. Unlike json.RawMessage it deliberately borrows
// the current line buffer, avoiding one full prompt copy per transcript row.
// It must never escape the parse callback.
type borrowedRawMessage []byte

func (message *borrowedRawMessage) UnmarshalJSON(content []byte) error {
	*message = content
	return nil
}

func parseClaudeTranscriptFile(
	ctx context.Context,
	file diskFile,
	start int64,
	transcript store.Transcript,
) (store.Transcript, int64, error) {
	unparsed := 0
	parsedOffset, bytesRead, err := claudetranscript.ReadLines(file.Path, start, func(line []byte, complete bool) {
		if !complete {
			return
		}
		if !relevantClaudeLine(line) {
			return
		}

		var record claudeRecord
		if err := claudetranscript.DecodeTolerant(line, &record); err != nil {
			unparsed++
			return
		}
		// Provenance is the only background signal. Claude Code stamps
		// sessionKind:"bg" on the records of every turn produced while nobody is
		// attached to the pane, which is exactly how the fleet drives its named
		// chats through `pfm chat call`; that marker measures attachment, not
		// who spawned the session, so reading it retroactively reclassified deep
		// interactive chats as machine work and dropped them from the picker.
		if sdkSpawned(record) {
			transcript.IsBG = true
		}
		// The session's directory is the first one any record carries, prompt
		// worth counting or not: a /clear successor's only record is the
		// /clear, and a session with no directory opens wherever its opener
		// stands.
		if transcript.CWD == "" {
			transcript.CWD = record.CWD
		}

		switch record.Type {
		case "custom-title", "agent-name":
			if title, ok := claudetranscript.TitleOf(record.Type, record.CustomTitle, record.AgentName); ok {
				transcript.CustomTitle = title
			}
		case "ai-title":
			transcript.AITitle = record.AITitle
		case claudeContinuedInRecord:
			// The newest handoff wins: a chat parked twice continues in the
			// session named last. A malformed id is not a handoff.
			if id := strings.TrimSpace(record.ContinuedIn); pfmengine.IsUUID(id) && id != file.ID {
				transcript.ContinuedIn = id
			}
		case messageRoleUser:
			if record.IsCompactSummary {
				return
			}
			prompt := claudetranscript.FlattenPromptText(json.RawMessage(record.Message.Content))
			if prompt == "" || naming.IsJunkPrompt(prompt) {
				return
			}
			if transcript.FirstPrompt == "" {
				transcript.FirstPrompt = prompt
			}
			if ownerTyped(record, prompt) {
				transcript.LastPrompt = prompt
			}
			transcript.PromptCount++
			// A real prompt written after the handoff means this session was
			// resumed under its own id and is a live chat again, not a
			// finished segment of its successor.
			transcript.ContinuedIn = ""
			if stamp, err := time.Parse(time.RFC3339Nano, record.Timestamp); err == nil &&
				stamp.UnixNano() > transcript.ActivityNS {
				transcript.ActivityNS = stamp.UnixNano()
			}
		}
	})
	warnUnparsedLines(ctx, file.Path, unparsed)
	if err != nil {
		return store.Transcript{}, bytesRead, err
	}

	transcript.UUID = file.ID
	transcript.Path = file.Path
	transcript.Size = file.Size
	transcript.MTimeNS = file.MTimeNS
	if start == 0 && transcript.ActivityNS == 0 {
		transcript.ActivityNS = file.MTimeNS
	}
	transcript.ParsedOffset = parsedOffset
	return transcript, bytesRead, nil
}

// sdkSpawned reports whether the Agent SDK drove this session instead of a
// human at a terminal. Workflow and subagent runs are launched through the SDK,
// which stamps every user record it writes with an sdk entrypoint and prompt
// source; an interactive chat carries "cli" and "typed" there. Those sessions
// are machine work, so they belong with the background rows rather than the
// picker's real chats.
func sdkSpawned(record claudeRecord) bool {
	if record.Type != messageRoleUser {
		return false
	}
	return record.PromptSource == "sdk" ||
		strings.HasPrefix(record.Entrypoint, "sdk-")
}

// ownerTyped reports whether a user record's prompt is his own words: not a
// skill's or a safety notice (isMeta), a hook's or a compaction's (rowSource),
// a plugin's or a peer's (origin, promptSource), nor a delivered message,
// which carries call's footer.
func ownerTyped(record claudeRecord, prompt string) bool {
	return !record.IsMeta && record.RowSource != "hook" && record.PromptSource != "system" &&
		(record.Origin.Kind == "" || record.Origin.Kind == "human") && !naming.Delivered(prompt) &&
		!claudetranscript.CompactionPluginText(prompt)
}

// claudeContinuedInRecord is the record type Claude Code writes when it moves
// a running chat into a background job that continues under a new session id.
const claudeContinuedInRecord = "continued-in"

func relevantClaudeLine(line []byte) bool {
	return bytes.Contains(line, []byte(`"continued-in"`)) ||
		bytes.Contains(line, []byte(`"custom-title"`)) ||
		bytes.Contains(line, []byte(`"agent-name"`)) ||
		bytes.Contains(line, []byte(`"ai-title"`)) ||
		bytes.Contains(line, []byte(`"type":"user"`)) ||
		bytes.Contains(line, []byte(`"isCompactSummary"`))
}
