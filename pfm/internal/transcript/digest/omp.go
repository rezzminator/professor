package digest

import (
	"cmp"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/pyvalue"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// An omp session file is a tree: its entries name their parents, and a chat
// that went back leaves the entries it left in the file. The digest shows the
// active branch, the one omp opens on, and counts every record of another
// branch in the SKIPPED line under its type and otherBranch.

const otherBranch = " (other branch)"

// ompLine is one record held until the whole file is read: which branch an
// entry is on is known only at the file's end.
type ompLine struct {
	line   int
	record transcript.OMPRecord
	node   int // -1 for a record outside the tree
}

// ompRecord holds one record; ompFinish digests them.
func (p *parsed) ompRecord(n int, raw []byte) {
	record, ok := transcript.DecodeOMPRecord(raw)
	if !ok {
		p.mark(n, dispSkipped, "unparseable line")
		return
	}
	held := ompLine{line: n, record: record, node: -1}
	if node, inTree := record.Node(); inTree {
		held.node = len(p.ompNodes)
		p.ompNodes = append(p.ompNodes, node)
	}
	p.ompLines = append(p.ompLines, held)
	p.mark(n, dispSkipped, typeOr(record.Type)) // its place in the order; ompFinish says what became of it
}

// ompFinish digests the held records along the active branch.
func (p *parsed) ompFinish() {
	branch := transcript.OMPActive(p.ompNodes)
	for _, parent := range branch.Missing {
		p.warnings = append(p.warnings, fmt.Sprintf("%sentry %s of %s is missing: its branch is read on from the "+
			"entry written before", warningPrefix, parent, p.path))
	}
	p.branches = branch.Others
	var slot transcript.OMPRecord
	for at := range p.ompLines {
		held := &p.ompLines[at]
		p.stamp(held.record.Timestamp)
		if held.record.Type == transcript.OMPTitle {
			slot = held.record
		}
		if held.node >= 0 && !branch.Active[held.node] && !held.record.Side() {
			p.offBranch++
			p.mark(held.line, dispSkipped, ompLabel(&held.record)+otherBranch)
			continue
		}
		p.ompEntry(held.line, &held.record, &slot)
	}
	p.ompLines, p.ompNodes = nil, nil
}

// ompLabel is a record's type as the SKIPPED line names it, with the word that tells it from its like.
func ompLabel(record *transcript.OMPRecord) string {
	label, detail := typeOr(record.Type), ""
	switch record.Type {
	case transcript.OMPMessageEntry:
		detail = "?"
		if message := record.DecodeMessage(); message != nil {
			detail = typeOr(message.Role)
		}
	case transcript.OMPModelUsage:
		detail = record.Purpose
	case "custom", "custom_message":
		detail = record.CustomType
	}
	return joinNonEmpty(".", label, detail)
}

// ompEntry digests one record of the active branch, or one outside the tree.
func (p *parsed) ompEntry(n int, record, slot *transcript.OMPRecord) {
	ts, label := record.Timestamp, ompLabel(record)
	note := func(text string) { p.add(&event{line: n, ts: ts, kind: kindNote, text: text}, label) }
	switch record.Type {
	case transcript.OMPTitle:
		p.title = record.Title
		p.mark(n, dispHeader, label)
	case transcript.OMPSession:
		p.ompHeader(n, record, slot)
	case transcript.OMPSessionInit:
		if record.Agent != "" {
			p.setMeta("agent_type", record.Agent)
		}
		p.mark(n, dispHeader, label)
	case transcript.OMPThinkingChange:
		if record.ThinkingLevel != "" {
			p.setMeta("effort", record.ThinkingLevel)
		}
		p.mark(n, dispHeader, label)
	case "title_change":
		p.mark(n, dispHeader, label)
	case transcript.OMPModelChange:
		text := "MODEL " + typeOr(record.Model)
		if record.Role != "" {
			text += " (" + record.Role + ")"
		}
		if record.Fallback != nil {
			text += " — left " + typeOr(record.Fallback.From) + ": " + record.Fallback.Reason
		}
		note(text)
	case transcript.OMPCompaction:
		text := compactedNote
		if record.TokensBefore > 0 {
			text += fmt.Sprintf(" (%d → %d tokens)", record.TokensBefore, record.TokensAfter)
		}
		note(joinNonEmpty(": ", text, record.Summary))
	case "branch_summary":
		note("BRANCH SUMMARY " + record.Summary)
	case "reset_boundary":
		note("CLEARED — the model no longer sees anything above")
	case "mode_change":
		note("MODE " + typeOr(record.Mode))
	case "custom_message":
		p.ompCustomMessage(n, record, label)
	case transcript.OMPMessageEntry:
		p.ompMessage(n, record, label)
	default:
		p.mark(n, dispSkipped, label)
	}
}

// ompHeader reads the session header: a sub-agent's names the session it works
// for, a fork's the one it was made from.
func (p *parsed) ompHeader(n int, record, slot *transcript.OMPRecord) {
	head := record.Head(slot)
	p.title = head.Title
	p.meta["cwd"], p.meta["session"] = head.CWD, head.ID
	switch {
	case head.ForkTrigger == transcript.OMPForkedByTask:
		p.meta["agent"] = strings.TrimSuffix(filepath.Base(p.path), ".jsonl")
		p.meta["session"] = typeOr(head.ParentSession)
		if id, ok := pfmengine.OMPFileID(head.ParentSession); ok {
			p.meta["session"] = id
		}
	case head.ParentSession != "":
		p.add(&event{
			line: n, ts: head.Timestamp, kind: kindNote,
			text: "FORKED from " + head.ParentSession + " (" + cmp.Or(head.ForkTrigger, "cause not recorded") + ")",
		}, record.Type)
		return
	}
	p.mark(n, dispHeader, record.Type)
}

// ompCustomMessage reads a message an extension or omp itself put in: one the
// person sent (a skill called by its command) is a prompt, another a note; one
// omp does not draw is skipped.
func (p *parsed) ompCustomMessage(n int, record *transcript.OMPRecord, label string) {
	text := pyvalue.Strip(transcript.FlatContent(record.Content))
	switch {
	case !record.Display:
		p.mark(n, dispSkipped, label+" (hidden)")
	case text == "":
		p.mark(n, dispSkipped, label+" (empty)")
	case record.Attribution == transcript.RoleUser:
		p.add(&event{line: n, ts: record.Timestamp, kind: kindPrompt, text: text, sub: record.CustomType}, label)
	default:
		p.add(&event{line: n, ts: record.Timestamp, kind: kindNote, text: text, sub: record.CustomType}, label)
	}
}

// branchesLine says when the file holds branches beside the one shown, "" when it holds none.
func branchesLine(p *parsed) string {
	if p.offBranch == 0 {
		return ""
	}
	return "BRANCHES " + strconv.Itoa(p.branches) + " other in this file, not shown: " + strconv.Itoa(p.offBranch) +
		" records, SKIPPED below as" + otherBranch
}
