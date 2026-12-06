package transcript

import (
	"encoding/json"

	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/pricing"
)

// contextOf is the context a Claude usage block reports: its prompt tokens.
// A context is one request's, never a sum, so a response that billed several
// requests (counts only in iterations, or an advisor consulted between two)
// reports its last request, the one that ran last; an advisor's request is
// another model's and never this one's.
func contextOf(usage pricing.UsageBlock) int64 {
	requests := usage.Requests()
	if len(requests) == 0 {
		return 0
	}
	return requests[len(requests)-1].Context()
}

// applyClaudeMeta folds one parsed Claude record into the run's facts.
func applyClaudeMeta(meta *Meta, state *metaScanState, parsed *metaRecord) {
	if parsed.IsSidechain {
		return
	}
	if parsed.Type == RoleUser && !parsed.IsMeta && !parsed.IsCompactSummary {
		prompt := FlattenPromptText(parsed.Message.Content)
		if prompt != "" && !naming.IsJunkPrompt(prompt) {
			meta.HumanPrompts++
		}
	}
	if parsed.Subtype == "compact_boundary" {
		if state.claudeUsageSeen {
			meta.CompactedAfterUsage = true
			meta.PostCompactTokens = parsed.CompactMetadata.PostTokens
		}
		return
	}
	if parsed.Type != "assistant" || parsed.Message.Model == "<synthetic>" {
		return
	}
	// One API response carries one usage, and its first record wins: Claude
	// Code re-appends the last reply after a compact_boundary under the same
	// message.id with its usage zeroed, which is no request of its own. A
	// turn a plugin hook answers is written the same way under a new id
	// (msg_hook_…): an all-zero usage is no request's measurement, so the
	// record neither relabels the model nor touches context or compact state.
	if parsed.Message.ID != "" && parsed.Message.ID == state.claudeUsageID {
		return
	}
	topZero, messageZero := zeroUsage(parsed.Usage), zeroUsage(parsed.Message.Usage)
	if (topZero || messageZero) && (topZero || len(parsed.Usage) == 0) &&
		(messageZero || len(parsed.Message.Usage) == 0) {
		return
	}
	// "<synthetic>" is the harness's own marker on records it wrote itself
	// (interrupts, tool errors); it is not a model anybody chose.
	if parsed.Message.Model != "" {
		if meta.Model != "" && meta.Model != parsed.Message.Model {
			// A new model's streaming record must not relabel the previous
			// model's prompt counters as its own completed request.
			meta.ContextKnown = false
		}
		meta.Model = parsed.Message.Model
	}
	used, known := usableContext(parsed.Usage)
	if !known {
		used, known = usableContext(parsed.Message.Usage)
	}
	if known {
		meta.ContextTokens = used
		meta.ContextKnown = true
		state.claudeUsageSeen, state.claudeUsageID = true, parsed.Message.ID
		meta.CompactedAfterUsage = false
		meta.PostCompactTokens = 0
	}
}

// zeroUsage reports a usage block present with every counter zero or absent
// and no iterations.
func zeroUsage(raw json.RawMessage) bool {
	var fields struct {
		Input      int64             `json:"input_tokens"`
		Read       int64             `json:"cache_read_input_tokens"`
		Created    int64             `json:"cache_creation_input_tokens"`
		Output     int64             `json:"output_tokens"`
		Iterations []json.RawMessage `json:"iterations"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &fields) != nil {
		return false
	}
	return fields.Input <= 0 && fields.Read <= 0 && fields.Created <= 0 && fields.Output <= 0 &&
		len(fields.Iterations) == 0
}

// usableContext is the context a usage block measured, known only when it is
// above zero. Every request Claude answers carries at least its system prompt,
// so a zero context is never a measurement, whatever wrote the record: a reply
// replayed after a compaction, a turn a plugin hook answered, an output-only or
// advisor-only block, or a shape Claude Code has yet to invent. The previous
// measurement stands instead. Iteration selection remains pricing's contract.
func usableContext(raw json.RawMessage) (int64, bool) {
	var usage pricing.UsageBlock
	if len(raw) == 0 || json.Unmarshal(raw, &usage) != nil {
		return 0, false
	}
	var fields struct {
		Input   *int64 `json:"input_tokens"`
		Read    *int64 `json:"cache_read_input_tokens"`
		Created *int64 `json:"cache_creation_input_tokens"`
	}
	if json.Unmarshal(raw, &fields) != nil {
		return 0, false
	}
	for _, counter := range []*int64{fields.Input, fields.Read, fields.Created} {
		if counter != nil && *counter < 0 {
			return 0, false
		}
	}
	if used := contextOf(usage); used > 0 {
		return used, true
	}
	return 0, false
}
