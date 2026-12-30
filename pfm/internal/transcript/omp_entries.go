package transcript

import (
	"bytes"
	"context"
	"slices"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/naming"
)

func isOMP(engine string) bool { return engine == string(pfmengine.OMP) }

// ompEntries is what one omp record says. One assistant message holds the
// whole response, so it is its text, then each tool call, in order. A record
// written beside the conversation (Side) says nothing of it.
func ompEntries(record *OMPRecord) []Entry {
	if record.Side() {
		return nil
	}
	switch record.Type {
	case OMPCompaction:
		if record.Summary == "" {
			return nil
		}
		return []Entry{{Role: RoleSummary, Text: record.Summary, Timestamp: record.Timestamp}}
	case OMPMessageEntry:
	default:
		return nil
	}
	message := record.DecodeMessage()
	if message == nil {
		return nil
	}
	switch message.Role {
	case RoleUser:
		text := Visible(message.Content)
		if text == "" || naming.IsJunkPrompt(text) {
			return nil
		}
		return []Entry{{Role: RoleUser, Text: text, Timestamp: record.Timestamp}}
	case OMPBashExecution:
		return []Entry{{Role: RoleTool, Tool: "bash", Input: message.Command, Timestamp: record.Timestamp}}
	case RoleAssistant:
		return ompAssistantEntries(message, record.Timestamp)
	}
	return nil
}

func ompAssistantEntries(message *OMPMessage, timestamp string) []Entry {
	var entries []Entry
	if text := Visible(message.Content); text != "" {
		entries = append(entries, Entry{Role: RoleAssistant, Text: text, Timestamp: timestamp})
	}
	for _, block := range message.Blocks() {
		if block.Type == OMPToolCallBlock && block.Name != "" {
			entries = append(entries, Entry{
				Role: RoleTool, Tool: block.Name, Input: string(bytes.TrimSpace(block.Arguments)), Timestamp: timestamp,
			})
		}
	}
	switch message.StopReason {
	case OMPStopError:
		text := message.ErrorMessage
		if text == "" {
			text = OMPStopError
		}
		entries = append(entries, Entry{Role: RoleAssistant, Text: text, Error: "unknown", Timestamp: timestamp})
	case OMPStopAborted:
		entries = append(entries, interruptedTurn("", timestamp))
	}
	return entries
}

// activeOMP is what pick keeps of the records on an omp session file's active
// branch, the one the chat goes on from, in file order. A record outside the
// tree is on every branch.
func activeOMP[T any](ctx context.Context, path string, pick func(record *OMPRecord) (T, bool)) ([]T, error) {
	type picked struct {
		node  int // -1 for a record outside the tree
		value T
	}
	var (
		nodes     []OMPNode
		found     []picked
		malformed int
	)
	_, _, err := ReadLines(path, 0, func(line []byte, complete bool) {
		if ctx.Err() != nil {
			return
		}
		record, ok := DecodeOMPRecord(line)
		if !ok {
			if complete && len(bytes.TrimSpace(line)) != 0 {
				malformed++
			}
			return
		}
		at := -1
		if node, inTree := record.Node(); inTree {
			at = len(nodes)
			nodes = append(nodes, node)
		}
		if value, keep := pick(&record); keep {
			found = append(found, picked{node: at, value: value})
		}
	})
	warnMalformedLines(path, malformed)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	branch := OMPActive(nodes)
	var kept []T
	for _, one := range found {
		if one.node < 0 || branch.Active[one.node] {
			kept = append(kept, one.value)
		}
	}
	return kept, nil
}

// allOMP is All over an omp session file: its active branch.
func allOMP(ctx context.Context, path string) ([]Entry, error) {
	groups, err := activeOMP(ctx, path, func(record *OMPRecord) ([]Entry, bool) {
		entries := ompEntries(record)
		return entries, len(entries) != 0
	})
	return slices.Concat(groups...), err
}
