package digest

import (
	"encoding/json"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/pyvalue"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

func (p *parsed) ompMessage(n int, record *transcript.OMPRecord, label string) {
	message := record.DecodeMessage()
	if message == nil {
		p.mark(n, dispSkipped, label)
		return
	}
	ts := record.Timestamp
	switch message.Role {
	case transcript.RoleUser:
		text := pyvalue.Strip(transcript.FlatContent(message.Content))
		if text == "" {
			p.mark(n, dispSkipped, label+" (empty)")
			return
		}
		ev := &event{line: n, ts: ts, kind: kindPrompt, text: text}
		if message.Attribution == transcript.OMPAttributeAgent {
			ev.sub = transcript.OMPAttributeAgent
		}
		p.add(ev, label)
	case transcript.RoleAssistant:
		p.ompAssistant(n, ts, label, message)
	case transcript.OMPToolResult:
		ev := p.pending[message.ToolCallID]
		if ev == nil {
			// The call is on no record of this branch: its output still shows.
			ev = &event{line: n, ts: ts, kind: kindCall, name: typeOr(message.ToolName)}
			p.events = append(p.events, ev)
		}
		delete(p.pending, message.ToolCallID)
		ev.setResult(transcript.FlatContent(message.Content), message.IsError, ts)
		p.mark(n, dispRendered, label)
	case transcript.OMPBashExecution, "pythonExecution":
		name, code := "!bash", message.Command
		if message.Role != transcript.OMPBashExecution {
			name, code = "!python", message.Code
		}
		p.add(&event{
			line: n, ts: ts, kind: kindCall, name: name, text: code, raw: code, cmd: true,
			result: &message.Output, err: message.ExitCode != nil && *message.ExitCode != 0,
		}, label)
	case "fileMention":
		names := make([]string, len(message.Files))
		for at := range message.Files {
			names[at] = message.Files[at].Path
		}
		p.add(&event{line: n, ts: ts, kind: kindPrompt, text: "[file " + strings.Join(names, ", ") + "]"}, label)
	case "developer", "custom", "hookMessage":
		p.add(&event{line: n, ts: ts, kind: kindNote, text: transcript.FlatContent(message.Content)}, label)
	default:
		p.mark(n, dispSkipped, label)
	}
}

// ompAssistant reads one response: its texts, its tool calls, and how it ended
// when that was an error or an abort. The last text of a response that stopped
// by itself is the final reply.
func (p *parsed) ompAssistant(n int, ts, label string, message *transcript.OMPMessage) {
	if message.Model != "" {
		p.setMeta("model", joinNonEmpty("/", message.Provider, message.Model))
	}
	blocks := message.Blocks()
	final := -1
	if message.StopReason == transcript.OMPStopFinal || message.StopReason == transcript.OMPStopLength {
		for at := range blocks {
			if blocks[at].Type == transcript.TextBlock && pyvalue.Strip(blocks[at].Text) != "" {
				final = at
			}
		}
	}
	shown, other := false, "empty"
	add := func(ev *event) {
		ev.line, ev.ts = n, ts
		p.events, shown = append(p.events, ev), true
	}
	for at := range blocks {
		block := &blocks[at]
		text := pyvalue.Strip(block.Text)
		switch {
		case block.Type == transcript.TextBlock && text != "":
			kind := kindReply
			if at == final {
				kind = kindFinal
			}
			add(&event{kind: kind, text: text})
		case block.Type == transcript.OMPToolCallBlock:
			name := typeOr(block.Name)
			ev := &event{
				kind: kindCall, name: name, text: ompTargets.target(name, block.Arguments),
				raw: pyvalue.Dumps(block.Arguments), cmd: name == toolBash,
			}
			p.pending[block.ID] = ev
			add(ev)
		case block.Type != transcript.TextBlock:
			other = typeOr(block.Type)
		}
	}
	switch message.StopReason {
	case transcript.OMPStopError:
		add(&event{kind: kindNote, text: joinNonEmpty(" — ", "ENGINE ERROR", message.ErrorMessage)})
	case transcript.OMPStopAborted:
		add(&event{kind: kindNote, text: joinNonEmpty(" — ", "ABORTED", message.ErrorMessage)})
	}
	if shown {
		p.mark(n, dispRendered, label)
		return
	}
	p.mark(n, dispSkipped, label+"."+other)
}

var ompTargets = toolTargets{
	shapes: map[string]targetShape{
		toolBash: commandTarget,
		toolRead: pathTarget,
		"write":  pathTarget,
		toolGrep: searchTarget,
		toolGlob: searchTarget,
	},
	search: []string{memberPattern, memberPath},
	path:   func(input json.RawMessage) json.RawMessage { return member(input, memberPath) },
	other:  []string{"title", memberURL, memberQuery},
}
