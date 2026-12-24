package headless

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/codexmeta"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// awaitRecord is the record Await follows: a Claude or Codex transcript file by its byte offset, or an OpenCode
// session in its store by the ids of the messages already read (an /undo removes messages: no count would do).
type awaitRecord struct {
	openCodeRoots []string
	codex         codexTurnRead
	openCodeOpen  bool
	openCodeSeen  map[string]bool
}

// name is what tells the chat's record from another: a session moves when
// OpenCode binds its own id to the seat.
func (record *awaitRecord) name(chat Chat) string {
	if chat.Engine == pfmengine.OpenCode {
		return chat.ID
	}
	return chat.Path
}

// moved says whether next is another record than previous, not a new spelling
// of it: a rollout Codex decompressed to resume it, or one file reached by a
// second path, keeps its offsets.
func (record *awaitRecord) moved(ctx context.Context, chat Chat, previous, next string) bool {
	if previous == "" {
		return false
	}
	return chat.Engine != pfmengine.OpenCode &&
		!sameTranscriptFile(ctx, previous, next) && codexmeta.PlainTwin(previous) != next
}

func (record *awaitRecord) read(
	ctx context.Context, chat Chat, name string, offset int64,
) (entries []transcript.Entry, next int64, err error) {
	if chat.Engine != pfmengine.OpenCode {
		return transcript.From(ctx, name, string(chat.Engine), offset)
	}
	rows, found, err := openCodeSession(ctx, record.openCodeRoots, name)
	if err != nil || !found {
		return nil, offset, err
	}
	entries, record.openCodeOpen, err = openCodeEntries(ctx, rows, record.openCodeSeen)
	return entries, int64(len(record.openCodeSeen)), err
}

// openCodeSession reads a session from the first root holding it; found false
// is a session not started yet.
func openCodeSession(
	ctx context.Context, roots []string, id string,
) (rows index.OpenCodeSessionRows, found bool, err error) {
	for _, root := range roots {
		rows, err = index.ReadOpenCodeSessionRows(ctx, root, id)
		if errors.Is(err, index.ErrNoOpenCodeStore) || errors.Is(err, index.ErrNoOpenCodeSession) {
			continue // not started yet, or another root's session
		}
		if err != nil {
			return rows, false, fmt.Errorf("read OpenCode session %s: %w", id, err)
		}
		return rows, true, nil
	}
	return index.OpenCodeSessionRows{}, false, nil
}

// turnOpen says whether the record proves the newest turn still runs, whatever
// its newest entry is.
func (record *awaitRecord) turnOpen(ctx context.Context, chat Chat, name string, offset int64) bool {
	switch chat.Engine {
	case pfmengine.Codex:
		open, _ := record.codex.open(ctx, name, offset)
		return open
	case pfmengine.OpenCode:
		return record.openCodeOpen
	}
	return false
}

// Frontier is the start of a wait past everything the chat's record holds, taken
// before speaking: a transcript's size, or the messages of an OpenCode session.
func Frontier(ctx context.Context, chat Chat, openCodeRoots []string) (AwaitOptions, error) {
	options := AwaitOptions{OpenCodeRoots: openCodeRoots}
	if chat.Engine != pfmengine.OpenCode {
		offset, err := transcript.Size(chat.Path)
		options.Offset = offset
		return options, err
	}
	rows, _, err := openCodeSession(ctx, openCodeRoots, chat.ID)
	for _, message := range rows.Messages {
		options.OffsetMessages = append(options.OffsetMessages, message.ID)
	}
	options.Offset = int64(len(options.OffsetMessages))
	return options, err
}

// openCodeEntries reads the messages of a session not yet seen, up to the first
// of those still being written, marks them seen, and says whether its turn still
// runs. An unseen message or part that cannot be read is an error.
func openCodeEntries(
	ctx context.Context, rows index.OpenCodeSessionRows, seen map[string]bool,
) (entries []transcript.Entry, open bool, err error) {
	partsOf := map[string][]index.OpenCodeRow{}
	for _, row := range rows.Parts {
		partsOf[row.MessageID] = append(partsOf[row.MessageID], row)
	}
	for _, row := range rows.Messages {
		unseen := !seen[row.ID]
		message, err := index.DecodeOpenCodeMessage(row.Data)
		if err != nil {
			if unseen {
				return nil, open, fmt.Errorf("await: OpenCode message %s: %w", row.ID, err)
			}
			obs.Logger(ctx).
				Warn("await: OpenCode message could not be read", "message", row.ID, obs.FieldErr, err.Error())
		}
		var parts []openCodePart
		if unseen {
			for _, held := range partsOf[row.ID] {
				var part openCodePart
				if err := json.Unmarshal([]byte(held.Data), &part); err != nil {
					return nil, open, fmt.Errorf("await: OpenCode part %s: %w", held.ID, err)
				}
				parts = append(parts, part)
			}
		}
		failure, failed := openCodeFailure(message.Error)
		var said []transcript.Entry
		switch message.Role {
		case transcript.RoleUser:
			open = true
			if unseen && len(parts) == 0 {
				return entries, open, nil // its text is not written yet
			}
			if text := openCodeTyped(parts); text != "" {
				said = []transcript.Entry{{Role: transcript.RoleUser, Text: text}}
			}
		case transcript.RoleAssistant:
			open = !failed && (message.Finish == "" || message.Finish == "tool-calls")
			if unseen && !failed && message.Finish == "" {
				return entries, open, nil
			}
			if message.Mode != "compaction" { // a summary answers nobody
				said = openCodeSaid(parts)
			}
			if failed {
				said = append(said, failure)
			}
		}
		if unseen {
			entries, seen[row.ID] = append(entries, said...), true
		}
	}
	return entries, open, nil
}

type openCodePart struct {
	Type      string `json:"type"`
	Text      string `json:"text"`
	Synthetic bool   `json:"synthetic"`
	Ignored   bool   `json:"ignored"`
	Tool      string `json:"tool"`
	State     struct {
		Input json.RawMessage `json:"input"`
	} `json:"state"`
}

// openCodeTyped is what the human typed of a user message, "" for OpenCode's own.
func openCodeTyped(parts []openCodePart) string {
	var texts []string
	for _, part := range parts {
		if part.Type == "text" && !part.Synthetic && !part.Ignored {
			texts = append(texts, part.Text)
		}
	}
	return strings.TrimSpace(strings.Join(texts, "\n"))
}

func openCodeSaid(parts []openCodePart) (said []transcript.Entry) {
	for _, part := range parts {
		switch {
		case part.Type == "text" && !part.Ignored && strings.TrimSpace(part.Text) != "":
			said = append(said, transcript.Entry{Role: transcript.RoleAssistant, Text: part.Text})
		case part.Type == "tool":
			said = append(said, transcript.Entry{
				Role: transcript.RoleTool, Tool: part.Tool, Input: string(part.State.Input),
			})
		}
	}
	return said
}

// openCodeFailure is the entry standing for an answer's error, {name, data {message}}.
func openCodeFailure(raw json.RawMessage) (transcript.Entry, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return transcript.Entry{}, false
	}
	var failure struct {
		Name string `json:"name"`
		Data struct {
			Message string `json:"message"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &failure); err != nil || failure.Name == "" {
		failure.Name = "error"
	}
	return transcript.Entry{Role: transcript.RoleAssistant, Text: failure.Data.Message, Error: failure.Name}, true
}
