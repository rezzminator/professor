package chat

import (
	"errors"

	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// lossOMP notes one line of an omp session file: a prompt with no answer after it, and a task call, omp's
// sub-agents, with no result. A message omp or an agent wrote itself awaits no answer.
func lossOMP(line []byte, pending map[string]bool, unanswered *bool) error {
	record, ok := transcript.DecodeOMPRecord(line)
	if !ok {
		return errors.New("record is not an object")
	}
	if record.Type == "" {
		return errors.New("record has no type")
	}
	if record.Type != transcript.OMPMessageEntry {
		return nil
	}
	message := record.DecodeMessage()
	if message == nil {
		return errors.New("message is missing or not an object")
	}
	switch message.Role {
	case transcript.RoleUser:
		if message.Attribution != transcript.OMPAttributeAgent {
			*unanswered = true
		}
	case transcript.RoleAssistant:
		*unanswered = message.StopReason == transcript.OMPStopError || message.StopReason == transcript.OMPStopAborted
		for _, block := range message.Blocks() {
			if block.Type != transcript.OMPToolCallBlock || block.Name != "task" {
				continue
			}
			if block.ID == "" {
				return errors.New("sub-agent toolCall has no id")
			}
			pending[block.ID] = true
		}
	case transcript.OMPToolResult:
		delete(pending, message.ToolCallID)
	}
	return nil
}
