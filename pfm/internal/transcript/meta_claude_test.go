package transcript

import (
	"strings"
	"testing"
)

// Context is the main chain's input occupancy of the last request (claude-opus-5-5 may state it only in
// usage.iterations, and an advisor iteration is another model's), and a compaction makes it stale.
func TestReadMetaClaudeContext(t *testing.T) {
	tests := []struct {
		name          string
		lines         string
		wantTokens    int64
		wantCompacted bool
		wantPost      int64
		wantModel     string
	}{
		{
			name:       "context excludes output tokens",
			lines:      `{"type":"assistant","message":{"usage":{"input_tokens":2,"cache_read_input_tokens":400,"cache_creation_input_tokens":98,"output_tokens":500}}}`,
			wantTokens: 500,
		},
		{
			name: "counts only in usage.iterations: the last one, never the stale 300",
			lines: `{"type":"assistant","message":{"usage":{"input_tokens":100,"cache_read_input_tokens":200}}}` + "\n" +
				`{"type":"assistant","message":{"usage":{"input_tokens":0,"output_tokens":0,"iterations":[` +
				`{"input_tokens":5,"cache_read_input_tokens":900,"output_tokens":40},` +
				`{"input_tokens":7,"cache_read_input_tokens":1200,"cache_creation_input_tokens":30,"output_tokens":9}]}}}`,
			wantTokens: 1237,
		},
		{
			name: "an advisor iteration never stands for the context",
			lines: `{"type":"assistant","message":{"usage":{"input_tokens":0,"output_tokens":0,"iterations":[` +
				`{"input_tokens":7,"cache_read_input_tokens":1200,"output_tokens":9,"type":"message"},` +
				`{"input_tokens":177,"cache_creation_input_tokens":89334,"output_tokens":1422,"type":"advisor_message","model":"claude-opus-5-5"}]}}}`,
			wantTokens: 1207,
		},
		{
			name: "an advised response: its last request, never the sum",
			lines: `{"type":"assistant","message":{"usage":{"input_tokens":4,"cache_read_input_tokens":175106,` +
				`"cache_creation_input_tokens":1442,"output_tokens":1240,"iterations":[` +
				`{"input_tokens":2,"cache_read_input_tokens":87277,"cache_creation_input_tokens":552,"output_tokens":26,"type":"message"},` +
				`{"input_tokens":177,"cache_creation_input_tokens":89334,"output_tokens":1422,"type":"advisor_message","model":"claude-opus-5-5"},` +
				`{"input_tokens":2,"cache_read_input_tokens":87829,"cache_creation_input_tokens":890,"output_tokens":1214,"type":"message"}]}}}`,
			wantTokens: 88721,
		},
		{
			name: "newer sidechain usage is ignored",
			lines: `{"type":"assistant","message":{"usage":{"input_tokens":100,"cache_read_input_tokens":200,"cache_creation_input_tokens":300}}}
{"type":"assistant","isSidechain":true,"message":{"usage":{"input_tokens":1000,"cache_read_input_tokens":2000,"cache_creation_input_tokens":3000}}}`,
			wantTokens: 600,
		},
		{
			name: "boundary after usage marks stale occupancy",
			lines: `{"type":"assistant","message":{"usage":{"input_tokens":100,"cache_read_input_tokens":200}}}
{"type":"system","subtype":"compact_boundary","compactMetadata":{"postTokens":41}}`,
			wantTokens:    300,
			wantCompacted: true,
			wantPost:      41,
		},
		{
			name: "boundary before usage is not newer",
			lines: `{"type":"system","subtype":"compact_boundary","compactMetadata":{"postTokens":41}}
{"type":"assistant","message":{"usage":{"input_tokens":100,"cache_read_input_tokens":200}}}`,
			wantTokens: 300,
		},
		{
			name: "new top-level usage clears compact state",
			lines: `{"type":"assistant","message":{"usage":{"input_tokens":100}}}
{"type":"system","subtype":"compact_boundary","compactMetadata":{"postTokens":41}}
{"type":"assistant","usage":{"input_tokens":7,"cache_read_input_tokens":8,"output_tokens":900}}`,
			wantTokens: 15,
		},
		{
			name: "output-only record does not clear compact state",
			lines: `{"type":"assistant","message":{"usage":{"input_tokens":100}}}
{"type":"system","subtype":"compact_boundary","compactMetadata":{"postTokens":41}}
{"type":"assistant","usage":{"output_tokens":900}}`,
			wantTokens:    100,
			wantCompacted: true,
			wantPost:      41,
		},
		{
			name: "reply replayed after the boundary keeps compact state",
			lines: `{"type":"assistant","message":{"id":"msg_reply","model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_read_input_tokens":134001,"cache_creation_input_tokens":1073,"output_tokens":588}}}
{"type":"system","subtype":"compact_boundary","compactMetadata":{"postTokens":2336}}
{"type":"user","isCompactSummary":true,"message":{"content":"summary of the work so far"}}
{"type":"assistant","message":{"id":"msg_reply","model":"claude-opus-5-5","usage":{"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":0}}}`,
			wantTokens:    135076,
			wantCompacted: true,
			wantPost:      2336,
		},
		{
			name: "reply a plugin hook answered after the boundary keeps compact state",
			lines: `{"type":"assistant","message":{"id":"msg_reply","model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_read_input_tokens":134001,"cache_creation_input_tokens":1073,"output_tokens":588}}}
{"type":"system","subtype":"compact_boundary","compactMetadata":{"postTokens":2336}}
{"type":"assistant","message":{"id":"msg_hook_90767da9-1125-47b5-ba7d-55a064391b86","model":"claude-opus-5-5","usage":{"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":0}}}`,
			wantTokens:    135076,
			wantCompacted: true,
			wantPost:      2336,
		},
		{
			name:      "a first reply with an empty usage still names the model",
			lines:     `{"type":"assistant","message":{"model":"claude-opus-5","usage":{}}}`,
			wantModel: "claude-opus-5",
		},
		{
			name: "next reply after the replay clears compact state",
			lines: `{"type":"assistant","message":{"id":"msg_reply","model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_read_input_tokens":134001,"cache_creation_input_tokens":1073,"output_tokens":588}}}
{"type":"system","subtype":"compact_boundary","compactMetadata":{"postTokens":2336}}
{"type":"assistant","message":{"id":"msg_reply","model":"claude-opus-5-5","usage":{"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":0}}}
{"type":"assistant","message":{"id":"msg_next","model":"claude-opus-5-5","usage":{"input_tokens":3,"cache_creation_input_tokens":2400,"output_tokens":9}}}`,
			wantTokens: 2403,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := writeTranscript(t, "claude.jsonl", test.lines+"\n")
			meta, err := ReadMeta(path, "cc")
			if err != nil {
				t.Fatalf("ReadMeta() error = %v", err)
			}
			if meta.ContextTokens != test.wantTokens ||
				meta.CompactedAfterUsage != test.wantCompacted ||
				meta.PostCompactTokens != test.wantPost ||
				(test.wantModel != "" && meta.Model != test.wantModel) {
				t.Fatalf(
					"meta = %#v, want tokens=%d compacted=%t post=%d model=%q",
					meta,
					test.wantTokens,
					test.wantCompacted,
					test.wantPost,
					test.wantModel,
				)
			}
		})
	}
}

func TestReadMetaClaudeCountsOnlyRealHumanPromptsAcrossWholeFile(t *testing.T) {
	content := `{"type":"user","message":{"content":"first real prompt"}}
` + strings.Repeat(`{"type":"assistant","message":{"content":"padding"}}
`, 12000) + `{"type":"user","isMeta":true,"message":{"content":"metadata prompt"}}
{"type":"user","isSidechain":true,"message":{"content":"sidechain prompt"}}
{"type":"user","isCompactSummary":true,"message":{"content":"compact summary"}}
{"type":"user","message":{"content":"<system-reminder>injected</system-reminder>"}}
{"type":"user","message":{"content":""}}
{"type":"assistant","message":{"content":"not a prompt"}}
{"type":"user","message":{"content":[{"type":"tool_result","content":"ignored"},{"type":"text","text":"second\nreal prompt"}]}}
`
	if len(content) <= 512<<10 {
		t.Fatalf("fixture size = %d, must exceed the retired tail window", len(content))
	}
	meta, err := ReadMeta(writeTranscript(t, "claude.jsonl", content), "cc")
	if err != nil {
		t.Fatalf("ReadMeta() error = %v", err)
	}
	if meta.HumanPrompts != 2 {
		t.Fatalf("human prompts = %d, want 2", meta.HumanPrompts)
	}
}
