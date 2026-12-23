package hookentry

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
)

const decisionBlock = "block"

// The waits for the slowest job, each just under the timeout Claude Code gives
// the event's hooks (30 s for a prompt's, else 600 s), so a slow guard keeps the
// time its own command had: a job still running then is reported and left, and
// the others' answers are delivered.
const (
	promptEventDeadline = 25 * time.Second
	hookEventDeadline   = 595 * time.Second
)

func eventDeadline(event string) time.Duration {
	if event == claudelaunch.HookEventUserPromptSubmit {
		return promptEventDeadline
	}
	return hookEventDeadline
}

// hookJobAnswer is what a hook command hands Claude Code.
type hookJobAnswer struct {
	code           int
	stdout, stderr []byte
}

// combineAnswers is the one answer that carries what each job's own command
// would have said. With at most one job writing to stdout and no other job
// failing, it is that job's answer verbatim; otherwise the answers fold into one
// JSON object (foldAnswers), since Claude Code reads one object per command.
func combineAnswers(event string, answers []hookJobAnswer) hookJobAnswer {
	var speaking, blocking, failing []hookJobAnswer
	var complaints []byte
	for _, answer := range answers {
		complaints = append(complaints, answer.stderr...)
		switch {
		case answer.code == hookBlockCode:
			blocking = append(blocking, answer)
		case answer.code != 0:
			failing = append(failing, answer)
		case len(bytes.TrimSpace(answer.stdout)) != 0:
			speaking = append(speaking, answer)
		}
	}
	switch {
	case len(blocking) != 0 && len(speaking) == 0 && len(failing) == 0:
		// Claude Code shows a block's stderr as its reason: only the blockers'.
		var reasons []byte
		for _, answer := range blocking {
			reasons = append(reasons, answer.stderr...)
		}
		return hookJobAnswer{code: hookBlockCode, stderr: reasons}
	case len(speaking) == 0 && len(failing) != 0 && len(blocking) == 0:
		return hookJobAnswer{code: failing[0].code, stderr: complaints}
	case len(speaking) == 0 && len(blocking) == 0:
		return hookJobAnswer{stderr: complaints}
	case len(speaking) == 1 && len(blocking)+len(failing) == 0:
		return hookJobAnswer{stdout: speaking[0].stdout, stderr: complaints}
	}
	return hookJobAnswer{stdout: foldAnswers(event, speaking, blocking, failing), stderr: complaints}
}

// permissionRank orders permission decisions as Claude Code settles several hooks'.
var permissionRank = map[string]int{"allow": 1, "ask": 2, "defer": 3, "deny": 4}

// foldAnswers folds several jobs' answers into one JSON object: a block stands
// with every blocker's reason, the strictest permission decision stands with
// each of its reasons, every context and message is carried whole, and a failed
// job is named in systemMessage. Any other field is its first writer's.
func foldAnswers(event string, speaking, blocking, failing []hookJobAnswer) []byte {
	folded, specific := map[string]any{}, map[string]any{}
	var blocks, reasons, contexts, messages []string
	decision := ""
	settle := func(next, reason string) {
		switch {
		case permissionRank[next] > permissionRank[decision]:
			decision, reasons = next, nil
		case next != decision:
			return
		}
		if reason != "" && !slices.Contains(reasons, reason) {
			reasons = append(reasons, reason)
		}
	}
	block := false
	for _, answer := range blocking {
		reason := strings.TrimSpace(string(answer.stderr))
		if event == preToolUseEvent {
			settle("deny", reason)
			continue
		}
		block, blocks = true, append(blocks, reason)
	}
	for _, answer := range speaking {
		text := strings.TrimSpace(string(answer.stdout))
		var object map[string]any
		if json.Unmarshal([]byte(text), &object) != nil {
			// Claude Code gives a model plain stdout on these two events alone.
			if event == clearNameStartEvent || event == claudelaunch.HookEventUserPromptSubmit {
				contexts = append(contexts, text)
			}
			continue
		}
		inner, _ := object["hookSpecificOutput"].(map[string]any)
		reason, _ := object["reason"].(string)
		if object["decision"] == decisionBlock {
			block = true
			if reason != "" {
				blocks = append(blocks, reason)
			}
		}
		if permission, _ := inner["permissionDecision"].(string); permission != "" {
			why, _ := inner["permissionDecisionReason"].(string)
			settle(permission, why)
		}
		if text, _ := inner["additionalContext"].(string); text != "" {
			contexts = append(contexts, text)
		}
		if text, _ := object["systemMessage"].(string); text != "" {
			messages = append(messages, text)
		}
		keepFirst(folded, object, "decision", "reason", "systemMessage", "hookSpecificOutput")
		keepFirst(specific, inner, "permissionDecision", "permissionDecisionReason", "additionalContext")
	}
	for _, answer := range failing {
		messages = append(messages, cmp.Or(
			strings.TrimSpace(string(answer.stderr)), fmt.Sprintf("a pfm %s hook failed: exit %d", event, answer.code),
		))
	}
	if block {
		folded["decision"], folded["reason"] = decisionBlock, strings.Join(blocks, "\n")
	}
	if len(messages) != 0 {
		folded["systemMessage"] = strings.Join(messages, "\n")
	}
	if decision != "" {
		specific["permissionDecision"], specific["permissionDecisionReason"] = decision, strings.Join(reasons, "\n\n")
	}
	if len(contexts) != 0 {
		specific["additionalContext"] = strings.Join(contexts, "\n\n")
	}
	if len(specific) != 0 {
		specific["hookEventName"] = event
		folded["hookSpecificOutput"] = specific
	}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	// Every value came out of a JSON decode or is a string: encoding cannot fail.
	_ = encoder.Encode(folded)
	return encoded.Bytes()
}

// keepFirst copies from's fields into, but those named and those already there.
func keepFirst(into, from map[string]any, but ...string) {
	for key, value := range from {
		if _, taken := into[key]; !taken && !slices.Contains(but, key) {
			into[key] = value
		}
	}
}
