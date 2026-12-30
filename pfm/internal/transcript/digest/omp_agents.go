package digest

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/pyvalue"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// isOMPSession reports a file that opens as an omp session does. One that
// cannot be read is no omp session here: the reader that opens it next says why.
func isOMPSession(path string) bool {
	_, err := transcript.ReadOMPHead(path)
	return err == nil
}

// ompAgents lists a session's sub-agents, theirs included: each by its file
// below the session's artifacts directory, its agent, title, span, records,
// size and tool calls, the earliest first.
func ompAgents(path string) (string, error) {
	head, err := transcript.ReadOMPHead(path)
	if err != nil {
		return "", runtimeFailure("cannot read %s: %v", path, err)
	}
	folder := transcript.OMPArtifactsDir(path)
	files, errs := transcript.OMPSubagents(path)
	if len(errs) != 0 {
		return "", runtimeFailure("sub-agent enumeration failed below %s: %s", folder, joinErrors(errs))
	}
	lines := []string{"SESSION " + head.ID + " · " + path}
	if len(files) == 0 {
		return lines[0] + "\nAGENTS 0 — no sub-agent session below " + folder + "\n", nil
	}
	rows := make([]agentRow, len(files))
	for at, file := range files {
		name, err := filepath.Rel(folder, file)
		if err != nil {
			name = file
		}
		rows[at] = readOMPAgentRow(file, name)
	}
	sortAgentRows(rows)
	lines = append(lines, fmt.Sprintf("AGENTS %d below %s", len(rows), folder))
	for _, row := range rows {
		lines = append(lines, row.text)
	}
	return strings.Join(lines, "\n") + "\n", nil
}

func readOMPAgentRow(path, name string) agentRow {
	var first, last *time.Time
	records, calls, agent, title := 0, 0, "agent ?", "no title"
	_, _, err := transcript.ReadLines(path, 0, func(line []byte, _ bool) {
		if pyvalue.Strip(string(line)) == "" {
			return
		}
		records++
		record, ok := transcript.DecodeOMPRecord(line)
		if !ok {
			return
		}
		if at, ok := parseStamp(record.Timestamp); ok {
			if first == nil || at.Before(*first) {
				first = &at
			}
			if last == nil || at.After(*last) {
				last = &at
			}
		}
		switch record.Type {
		case transcript.OMPTitle:
			title = cmp.Or(record.Title, title)
		case transcript.OMPSessionInit:
			agent = cmp.Or(record.Agent, agent)
		case transcript.OMPMessageEntry:
			message := record.DecodeMessage()
			if message == nil || message.Role != transcript.RoleAssistant {
				return
			}
			for _, block := range message.Blocks() {
				if block.Type == transcript.OMPToolCallBlock {
					calls++
				}
			}
		}
	})
	info, statErr := os.Stat(path)
	if err = errors.Join(err, statErr); err != nil {
		return agentRow{text: name + " · READ ERROR " + pyvalue.OneLine(err.Error())}
	}
	span := noTimestamps
	if first != nil {
		span = first.Format("2006-01-02 15:04:05") + "Z → " + last.Format("2006-01-02 15:04:05") + "Z"
	}
	return agentRow{first: first, text: fmt.Sprintf("%s · %s · %s · %s · %d records · %s · %d calls", name, agent,
		title, span, records, sizeText(int(info.Size())), calls)}
}
