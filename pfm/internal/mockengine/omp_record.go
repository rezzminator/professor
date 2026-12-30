package mockengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"uuid"

	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// put adds one entry below the active leaf: to the file once it exists, else to the held ones.
func (session *ompSession) put(entry map[string]any) {
	id := strings.ReplaceAll(uuid.NewV4().String(), "-", "")[:8]
	entry["id"], entry["parentId"], entry["timestamp"] = id, session.leaf, stamp(time.Now())
	session.leaf = id
	session.held = append(session.held, entry)
}

// flush writes the held records, the title slot before the first of them.
func (session *ompSession) flush() error {
	if !session.written {
		slot, err := ompTitleSlot(session.title, "auto")
		if err != nil {
			return err
		}
		if err := appendLine(session.path, slot); err != nil {
			return err
		}
		session.written = true
	}
	for _, entry := range session.held {
		line, err := json.Marshal(entry)
		if err != nil {
			return fmt.Errorf("encode omp entry: %w", err)
		}
		if err := appendLine(session.path, line); err != nil {
			return err
		}
	}
	session.held = nil
	return nil
}

// record puts one entry and, once the session has a file or replied, writes it.
func (session *ompSession) record(entry map[string]any) error {
	session.put(entry)
	if !session.replied && !session.written {
		return nil
	}
	return session.flush()
}

// ompSlotBytes is the size of omp's title slot, its newline included.
const ompSlotBytes = 256

// ompTitleSlot is the slot without its newline, padded to its fixed size; a
// title too long for it is cut.
func ompTitleSlot(title, source string) ([]byte, error) {
	encode := func(title, pad string) ([]byte, error) {
		return json.Marshal(struct {
			Type      string `json:"type"`
			Version   int    `json:"v"`
			Title     string `json:"title"`
			Source    string `json:"source"`
			UpdatedAt string `json:"updatedAt"`
			Pad       string `json:"pad"`
		}{transcript.OMPTitle, 1, title, source, stamp(time.Now()), pad})
	}
	for runes := []rune(title); ; runes = runes[:len(runes)-1] {
		slot, err := encode(string(runes), "")
		if err != nil {
			return nil, fmt.Errorf("encode omp title slot: %w", err)
		}
		if room := ompSlotBytes - 1 - len(slot); room >= 0 {
			return encode(string(runes), strings.Repeat(" ", room))
		}
		if len(runes) == 0 {
			return nil, errors.New("omp title slot has no room for its own members")
		}
	}
}

func (session *ompSession) composerGlyph() string                 { return session.proc.script.Pane.Composer }
func (session *ompSession) busyLine(time.Duration, Tokens) string { return "⠋ Working…" }
func (session *ompSession) compactedLine() string                 { return session.proc.script.Pane.Compacted }

func (session *ompSession) start(bool) error {
	bound, err := bindSeat(session.proc, engineOMP, session.path)
	session.seat = bound
	return err
}

func (session *ompSession) prompt(string) (string, error) { return "", nil }

func ompText(text string) []map[string]any {
	return []map[string]any{{keyType: blockText, blockText: text}}
}

func (session *ompSession) recordUser(text string) error {
	if session.title == "" {
		session.title = firstWords(text)
	}
	return session.message(map[string]any{keyRole: roleUser, keyContent: ompText(text), "attribution": roleUser})
}

func (session *ompSession) message(message map[string]any) error {
	message["timestamp"] = time.Now().UnixMilli()
	return session.record(map[string]any{keyType: transcript.OMPMessageEntry, "message": message})
}

// assistant records one response, the first one creating the session's file.
func (session *ompSession) assistant(content []map[string]any, stop string, usage Tokens) error {
	session.replied = true
	return session.message(map[string]any{
		keyRole: roleAssistant, keyContent: content, "api": fixtureProvider, "provider": session.provider,
		keyModel: session.model, "stopReason": stop,
		"usage": map[string]any{
			keyInput: usage.Input, keyOutput: usage.Output,
			"cacheRead": usage.CacheRead, "cacheWrite": usage.CacheCreation,
			"totalTokens": usage.contextTokens() + usage.Output, "cost": map[string]any{"total": usageCost(usage)},
		},
	})
}

func (session *ompSession) recordAssistant(reply string, usage Tokens) error {
	return session.assistant(ompText(reply), transcript.OMPStopFinal, usage)
}

func (session *ompSession) interrupt() error {
	return session.assistant([]map[string]any{}, transcript.OMPStopAborted, Tokens{})
}

// tool records a call and its result, "done"; the mock carries no omp tool out.
func (session *ompSession) tool(step Step) (string, error) {
	if step.Perform {
		return "", errors.New("the mock carries no omp tool out")
	}
	input := step.Input
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	id := "toolu_" + uuid.NewV4().String()[:8]
	if err := session.assistant([]map[string]any{{
		keyType: transcript.OMPToolCallBlock, "id": id, keyName: step.Tool, keyArguments: input,
	}}, transcript.OMPStopToolUse, session.proc.script.Tokens); err != nil {
		return "", err
	}
	return "", session.message(map[string]any{
		keyRole: transcript.OMPToolResult, "toolCallId": id, "toolName": step.Tool, keyContent: ompText("done"),
		"isError": false,
	})
}

func (session *ompSession) compact(step Step) error {
	return session.record(map[string]any{
		keyType: transcript.OMPCompaction, "summary": "FIXTURE summary", "firstKeptEntryId": session.leaf,
		"tokensBefore": session.proc.script.Tokens.contextTokens(), "tokensAfter": step.PostTokens,
	})
}

// rename is omp's /rename: the title slot rewritten in place, its size kept, and an entry that records it.
func (session *ompSession) rename(name string) (returnErr error) {
	session.title = name
	if err := session.record(map[string]any{keyType: "title_change", "title": name, keySource: roleUser}); err != nil {
		return err
	}
	if !session.written {
		return nil
	}
	slot, err := ompTitleSlot(name, roleUser)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(session.path, os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open omp session to rename: %w", err)
	}
	defer func() { returnErr = errors.Join(returnErr, file.Close()) }()
	if _, err := file.WriteAt(slot, 0); err != nil {
		return fmt.Errorf("rewrite omp title slot: %w", err)
	}
	return nil
}

func (session *ompSession) background(Step) (string, error) {
	return "", errors.New("omp background sub-agents are unpinned in this mock")
}

func (session *ompSession) mcp(Step) error {
	return errors.New("omp MCP wiring is unpinned in this mock; the step is refused, not guessed")
}

// clear is omp's /clear: the same session goes on past a boundary the model sees nothing above.
func (session *ompSession) clear() error {
	return session.record(map[string]any{keyType: "reset_boundary"})
}

func (session *ompSession) statusLine(Tokens) (string, error) { return "", nil }
func (session *ompSession) statusRefresh() time.Duration      { return 0 }

func (session *ompSession) finish(string) error {
	var result error
	if session.written {
		result = session.record(map[string]any{
			keyType: "custom", "customType": "session_exit",
			"data": map[string]any{"reason": "dispose", "kind": "normal"},
		})
	}
	if session.seat != nil {
		result = errors.Join(result, session.seat.release())
		session.seat = nil
	}
	return result
}
