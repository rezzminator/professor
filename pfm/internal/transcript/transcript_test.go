package transcript

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/codexmeta"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// claudeLines and codexLines are the record shapes each engine actually
// writes, taken from live files: a Claude registry jsonl and a Codex rollout.
const claudeLines = `{"type":"user","timestamp":"t1","message":{"role":"user","content":"ship the fix"}}
{"type":"user","timestamp":"t2","message":{"role":"user","content":"<system-reminder>ignore me</system-reminder>"}}
{"type":"user","timestamp":"t3","message":{"role":"user","content":"<command-name>/compact</command-name>"}}
{"type":"assistant","timestamp":"t4","message":{"role":"assistant","content":[{"type":"tool_use","name":"Bash","input":{"command":"go test ./..."}}]}}
{"type":"assistant","timestamp":"t5","message":{"role":"assistant","content":[{"type":"text","text":"tests are green"}]}}
{"type":"assistant","timestamp":"t6","isSidechain":true,"message":{"role":"assistant","content":[{"type":"text","text":"subagent chatter"}]}}
{"type":"summary","timestamp":"t7","summary":"we fixed the picker"}
`

const codexLines = `{"timestamp":"t1","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"read the report"}]}}
{"timestamp":"t2","type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"<permissions instructions>"}]}}
{"timestamp":"t3","type":"response_item","payload":{"type":"custom_tool_call","name":"exec","input":"const r = await tools.exec_command({\"cmd\":\"ls\"})"}}
{"timestamp":"t4","type":"response_item","payload":{"type":"function_call","name":"spawn_agent","arguments":"{\"agent_type\":\"gitter\"}"}}
{"timestamp":"t5","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"the report is clean"}]}}
{"timestamp":"t6","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":23515},"model_context_window":272000}}}
`

func writeTranscript(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestParseKeepsWhatWasSaidAndDropsTheRest pins both engines' record shapes at
// once: what a reader wants, and every category of line that must never reach
// one (sidechains, harness reminders, slash-command records, the permissions
// preamble Codex writes as a "developer" turn).
func TestParseKeepsWhatWasSaidAndDropsTheRest(t *testing.T) {
	for _, testCase := range []struct {
		engine  string
		content string
		want    []string
	}{
		{
			// A member of another type reads as absent; the line still says what it said.
			engine:  "cc",
			content: `{"type":"user","isSidechain":"no","message":{"content":"odd flag kept"}}` + "\n",
			want:    []string{"U odd flag kept"},
		},
		{
			engine:  "cc",
			content: claudeLines,
			want: []string{
				"U ship the fix",
				"T Bash|{\"command\":\"go test ./...\"}",
				"A tests are green",
				"S we fixed the picker",
			},
		},
		{
			engine:  "cx",
			content: codexLines,
			want: []string{
				"U read the report",
				`T exec|const r = await tools.exec_command({"cmd":"ls"})`,
				`T spawn_agent|{"agent_type":"gitter"}`,
				"A the report is clean",
			},
		},
		{
			// A turn the model server ended: Codex writes no assistant
			// message, only a task_complete carrying the error; a
			// task_complete without one is no entry at all.
			engine: "cx",
			content: strings.Join([]string{
				`{"type":"event_msg","payload":{"type":"user_message","message":"read the report"}}`,
				`{"type":"response_item","payload":{"type":"custom_tool_call","name":"exec","input":"ls"}}`,
				`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-0001","last_agent_message":null,"error":{"message":"Selected model is at capacity. Please try a different model.","codex_error_info":"server_overloaded"}}}`,
				`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-0002","last_agent_message":"done","error":null}}`,
				`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-0003","last_agent_message":"done"}}`,
				`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-0004","error":{"message":"stream closed","codex_error_info":{"response_stream_disconnected":{"http_status_code":502}}}}}`,
				`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-0005","error":{"message":"no kind"}}}`,
			}, "\n") + "\n",
			want: []string{
				"U read the report",
				"T exec|ls",
				"E server_overloaded: Selected model is at capacity. Please try a different model.",
				"E response_stream_disconnected: stream closed",
				"E unknown: no kind",
			},
		},
		{
			// Claude's synthetic API-error message is the assistant entry it
			// always was, now carrying its kind.
			engine: "cc",
			content: strings.Join([]string{
				`{"type":"user","message":{"role":"user","content":"ship the fix"}}`,
				`{"type":"assistant","isApiErrorMessage":true,"error":"rate_limit","message":{"role":"assistant","model":"<synthetic>","content":[{"type":"text","text":"API Error: 429 rate limited"}]}}`,
				`{"type":"assistant","isApiErrorMessage":true,"message":{"role":"assistant","content":[{"type":"text","text":"API Error: no kind"}]}}`,
				`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"tests are green"}]}}`,
			}, "\n") + "\n",
			want: []string{
				"U ship the fix",
				"E rate_limit: API Error: 429 rate limited",
				"E unknown: API Error: no kind",
				"A tests are green",
			},
		},
		{
			// An interrupted turn stands in the assistant's place on both
			// engines: Codex writes turn_aborted, Claude a user record whose
			// text is the interrupt marker (which IsJunkPrompt would drop).
			engine: "cx",
			content: strings.Join([]string{
				`{"type":"event_msg","payload":{"type":"user_message","message":"read the report"}}`,
				`{"type":"response_item","payload":{"type":"custom_tool_call","name":"exec","input":"make build"}}`,
				`{"type":"event_msg","payload":{"type":"turn_aborted","turn_id":"turn-0001","reason":"interrupted"}}`,
				`{"type":"event_msg","payload":{"type":"turn_aborted","turn_id":"turn-0002"}}`,
			}, "\n") + "\n",
			want: []string{
				"U read the report",
				"T exec|make build",
				"A [turn aborted: interrupted]",
				"A [turn aborted: interrupted]",
			},
		},
		{
			engine: "cc",
			content: strings.Join([]string{
				`{"type":"user","message":{"role":"user","content":"ship the fix"}}`,
				`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Bash","input":{}}]}}`,
				`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}}`,
				`{"type":"user","message":{"role":"user","content":"[Request interrupted by user]"}}`,
				`{"type":"user","message":{"role":"user","content":"[Request failed: not an interrupt]"}}`,
			}, "\n") + "\n",
			want: []string{
				"U ship the fix",
				"T Bash|{}",
				"A [turn aborted: interrupted]",
				"A [turn aborted: interrupted]",
			},
		},
	} {
		t.Run(testCase.engine, func(t *testing.T) {
			path := writeTranscript(t, "chat.jsonl", testCase.content)
			entries, truncated, err := Tail(
				context.Background(),
				path,
				testCase.engine,
				100,
				0,
			)
			if err != nil {
				t.Fatalf("Tail() error = %v", err)
			}
			if truncated {
				t.Fatal("a 100-entry window over a 7-line file reported truncation")
			}
			got := make([]string, 0, len(entries))
			for _, entry := range entries {
				got = append(got, Condensed(entry))
			}
			if strings.Join(got, "\n") != strings.Join(testCase.want, "\n") {
				t.Fatalf("entries\n got: %v\nwant: %v", got, testCase.want)
			}
		})
	}
}

// Tail reads a plain file backward from its end, a chunk at a time, and a
// compressed rollout forward: both keep the newest lastN entries and say
// whether any earlier entry exists. Every row runs at chunk sizes that cut its
// lines anywhere, and a malformed complete line is logged only when the read
// reached it.
func TestTailKeepsTheNewestAndReportsTruncation(t *testing.T) {
	user := func(text string) string {
		return `{"type":"user","message":{"role":"user","content":"` + text + `"}}`
	}
	answer := func(text string) string {
		return `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"` + text + `"}]}}`
	}
	lines := func(lines ...string) string { return strings.Join(lines, "\n") }
	oversized := answer(strings.Repeat("x", 3*tailChunk))
	for _, testCase := range []struct {
		name          string
		content       string
		lastN         int
		maxBytes      int
		want          []string
		wantTruncated bool
		wantMalformed []string
	}{
		{"recorded shapes", claudeLines, 2, 0, []string{"A tests are green", "S we fixed the picker"}, true, nil},
		{"newest of several", lines(user("p1"), answer("a1"), user("p2"), answer("a2"), ""), 2, 0, []string{"U p2", "A a2"}, true, nil},
		{"exactly lastN", lines(user("p1"), answer("a1"), ""), 2, 0, []string{"U p1", "A a1"}, false, nil},
		{"lastN beyond the entries", lines(user("p1"), answer("a1"), ""), 5, 0, []string{"U p1", "A a1"}, false, nil},
		{"last line without its newline", lines(user("p1"), answer("a1")), 1, 0, []string{"A a1"}, true, nil},
		{"partial trailing record", lines(user("p1"), answer("a1"), `{"type":"user","mess`), 1, 0, []string{"A a1"}, true, nil},
		{"malformed line inside the read", lines(user("p1"), "{not json", "", answer("a1"), ""), 1, 0, []string{"A a1"}, true, []string{"1"}},
		{"malformed line before the read", lines("{not json", user("p1"), answer("a1"), ""), 1, 0, []string{"A a1"}, true, nil},
		{"oversized lines", lines(oversized, user("p1"), oversized, ""), 2, 5, []string{"U p1", "A xxxxx"}, true, nil},
		{"empty file", "", 1, 0, nil, false, nil},
		{"no entries at all", lines("", "", "{not json", ""), 3, 0, nil, false, []string{"1"}},
	} {
		for _, chunk := range []int64{1, 7, tailChunk} {
			t.Run(fmt.Sprintf("%s/chunk %d", testCase.name, chunk), func(t *testing.T) {
				restore := tailReadChunk
				tailReadChunk = chunk
				t.Cleanup(func() { tailReadChunk = restore })
				_, recorder := obs.Test(t)
				path := writeTranscript(t, "chat.jsonl", testCase.content)
				entries, truncated, err := Tail(context.Background(), path, "cc", testCase.lastN, testCase.maxBytes)
				if err != nil {
					t.Fatalf("Tail(%s) error = %v", path, err)
				}
				var logged []string
				for _, record := range recorder.Records() {
					if record.Message == "transcript.lines_malformed" {
						rows, _ := record.Field("rows")
						logged = append(logged, fmt.Sprint(rows))
					}
				}
				assertTail(t, path, entries, truncated, testCase.want, testCase.wantTruncated)
				if !slices.Equal(logged, testCase.wantMalformed) {
					t.Fatalf("lines_malformed logs of %s = %v, want %v", path, logged, testCase.wantMalformed)
				}
			})
		}
		t.Run(testCase.name+"/compressed", func(t *testing.T) {
			path, err := codexmeta.CompressRollout(writeTranscript(t, "rollout.jsonl", testCase.content))
			if err != nil {
				t.Fatal(err)
			}
			entries, truncated, err := Tail(context.Background(), path, "cc", testCase.lastN, testCase.maxBytes)
			if err != nil {
				t.Fatalf("Tail(%s) error = %v", path, err)
			}
			assertTail(t, path, entries, truncated, testCase.want, testCase.wantTruncated)
		})
	}
}

func assertTail(t *testing.T, path string, entries []Entry, truncated bool, want []string, wantTruncated bool) {
	t.Helper()
	var got []string
	for _, entry := range entries {
		got = append(got, Condensed(entry))
	}
	if !slices.Equal(got, want) || truncated != wantTruncated {
		t.Fatalf("Tail(%s) = %q truncated=%v, want %q truncated=%v", path, got, truncated, want, wantTruncated)
	}
}

func TestLastFindsTheNewestAssistantTurn(t *testing.T) {
	path := writeTranscript(t, "chat.jsonl", claudeLines)
	entries, _, err := Tail(context.Background(), path, "cc", 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	entry, found := Last(entries, RoleAssistant)
	if !found || entry.Text != "tests are green" {
		t.Fatalf("last assistant = %#v found=%t", entry, found)
	}
}

func TestLastExchangeIsEngineAgnosticAndKeepsTools(t *testing.T) {
	tests := []struct {
		engine  string
		content string
	}{
		{
			engine: "cc",
			content: `{"type":"user","message":{"role":"user","content":"older question"}}
{"type":"assistant","message":{"role":"assistant","content":"older answer"}}
{"type":"user","message":{"role":"user","content":"latest question"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Read","input":{"file_path":"prepared.md"}}]}}
{"type":"assistant","message":{"role":"assistant","content":"latest answer"}}
`,
		},
		{
			engine: "cx",
			content: `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"older question"}]}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"older answer"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"latest question"}]}}
{"type":"response_item","payload":{"type":"function_call","name":"read_file","arguments":"{\"path\":\"prepared.md\"}"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"latest answer"}]}}
`,
		},
	}
	for _, test := range tests {
		t.Run(test.engine, func(t *testing.T) {
			entries, err := All(context.Background(), writeTranscript(t, "exchange.jsonl", test.content), test.engine)
			if err != nil {
				t.Fatal(err)
			}
			prompt, response, ok := LastExchange(entries)
			if !ok || len(prompt) != 1 || Condensed(prompt[0]) != "U latest question" {
				t.Fatalf("prompt=%#v ok=%t", prompt, ok)
			}
			if len(response) != 2 || !strings.HasPrefix(Condensed(response[0]), "T ") ||
				Condensed(response[1]) != "A latest answer" {
				t.Fatalf("response=%#v", response)
			}
		})
	}
}

func TestLastExchangeNamesPartialAndMissingShapesWithoutGuessing(t *testing.T) {
	prompt, response, ok := LastExchange([]Entry{
		{Role: RoleAssistant, Text: "orphan answer"},
		{Role: RoleUser, Text: "new question"},
		{Role: RoleTool, Tool: "Bash", Input: "go test ./..."},
	})
	if !ok || len(prompt) != 1 || len(response) != 1 || response[0].Role != RoleTool {
		t.Fatalf("partial prompt=%#v response=%#v ok=%t", prompt, response, ok)
	}
	if prompt, response, ok := LastExchange(
		[]Entry{{Role: RoleAssistant, Text: "orphan"}},
	); ok || prompt != nil ||
		response != nil {
		t.Fatalf("missing prompt=%#v response=%#v ok=%t", prompt, response, ok)
	}
}

// A rollout Codex compressed reads through every reader as its plain form.
func TestACompressedRolloutReadsAsItsLines(t *testing.T) {
	compressed, err := codexmeta.CompressRollout(writeTranscript(t, "rollout-2026-09-23T12-07-24-t1.jsonl", codexLines))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"U read the report",
		`T exec|const r = await tools.exec_command({"cmd":"ls"})`,
		`T spawn_agent|{"agent_type":"gitter"}`,
		"A the report is clean",
	}
	all, err := All(context.Background(), compressed, "cx")
	if got := condensedAll(all); err != nil || !slices.Equal(got, want) {
		t.Fatalf("All(%s) = %q, %v; want %q", compressed, got, err, want)
	}
	tail, truncated, err := Tail(context.Background(), compressed, "cx", 1, 0)
	if got := condensedAll(tail); err != nil || !truncated || !slices.Equal(got, want[3:]) {
		t.Fatalf("Tail(%s, 1) = %q, truncated=%t, %v; want %q", compressed, got, truncated, err, want[3:])
	}
	meta, err := ReadMeta(compressed, "cx")
	if err != nil || meta.ContextWindow != 272000 {
		t.Fatalf("ReadMeta(%s) = %#v, %v; want window 272000", compressed, meta, err)
	}
	if size, err := Size(compressed); err != nil || size != int64(len(codexLines)) {
		t.Fatalf("Size(%s) = %d, %v; want its lines' %d bytes", compressed, size, err, len(codexLines))
	}
	firstLine := int64(strings.Index(codexLines, "\n") + 1)
	for _, offset := range []int64{0, firstLine} {
		entries, consumed, err := From(context.Background(), compressed, "cx", offset)
		if got, wantFrom := condensedAll(entries), want[min(offset, 1):]; err != nil ||
			consumed != int64(len(codexLines)) || !slices.Equal(got, wantFrom) {
			t.Fatalf("From(%s, %d) = %q, consumed %d, %v; want %q, consumed %d",
				compressed, offset, got, consumed, err, wantFrom, len(codexLines))
		}
	}
	reading, err := new(Reader).Read(context.Background(), compressed, "cx", TextCap)
	if err != nil || !reading.HasLast || Condensed(reading.Last) != want[3] || reading.Meta.ContextWindow != 272000 {
		t.Fatalf("Reader.Read(%s) = %#v, %v; want the last entry %q", compressed, reading, err, want[3])
	}
}

func condensedAll(entries []Entry) []string {
	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, Condensed(entry))
	}
	return got
}

func TestReadMetaTakesTheLiveModelAndContext(t *testing.T) {
	codex := writeTranscript(t, "rollout.jsonl", codexLines)
	meta, err := ReadMeta(codex, "cx")
	if err != nil {
		t.Fatalf("ReadMeta() error = %v", err)
	}
	if meta.ContextKnown || meta.ContextTokens != 0 || meta.ContextWindow != 272000 {
		t.Fatalf("codex meta = %#v", meta)
	}
	if percent := meta.ContextPercent(); percent != 0 {
		t.Fatalf("context percent = %f, want unknown, never cumulative lifetime usage", percent)
	}

	claude := writeTranscript(
		t,
		"claude.jsonl",
		`{"type":"assistant","message":{"model":"claude-opus-5","usage":{"input_tokens":2,"cache_read_input_tokens":400,"cache_creation_input_tokens":98}}}
{"type":"assistant","message":{"model":"<synthetic>","usage":{"input_tokens":0,"output_tokens":0}}}
`,
	)
	meta, err = ReadMeta(claude, "cc")
	if err != nil {
		t.Fatalf("ReadMeta() error = %v", err)
	}
	if meta.Model != "claude-opus-5" {
		t.Fatalf("model = %q — <synthetic> is the harness, not a choice", meta.Model)
	}
	if meta.ContextTokens != 500 {
		t.Fatalf("context tokens = %d, want 500 (cache reads ARE context)", meta.ContextTokens)
	}
	// No window is stated anywhere in a Claude transcript, so the percentage
	// must stay unknown rather than be guessed from a model name.
	if percent := meta.ContextPercent(); percent != 0 {
		t.Fatalf("context percent = %f, want 0 (unknown)", percent)
	}
}

// One line the reader cannot take — over the line bound, or a member of another
// type — costs only itself: every other line, and the rest of that one, applies.
func TestReadMetaKeepsEveryLineItCanRead(t *testing.T) {
	huge := `{"type":"user","message":{"content":"` + strings.Repeat("x", metaMaxLine+1) + `"}}`
	for _, testCase := range []struct {
		name, engine string
		lines        []string
		want         Meta
	}{
		{
			"claude: an oversized line and an odd isMeta", "cc",
			[]string{
				`{"type":"assistant","message":{"model":"m1","usage":{"input_tokens":10}}}`,
				huge,
				`{"type":"user","isMeta":"yes","message":{"content":"real prompt"}}`,
				`{"type":"assistant","message":{"model":"m2","usage":{"input_tokens":20}}}`,
			},
			Meta{Model: "m2", ContextKnown: true, ContextTokens: 20, HumanPrompts: 1, SkippedLines: 1},
		},
		{
			"codex: an odd window beside a readable context", "cx",
			[]string{
				`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":5},"model_context_window":"big"}}}`,
			},
			Meta{ContextKnown: true, ContextTokens: 5},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			path := writeTranscript(t, "odd.jsonl", strings.Join(testCase.lines, "\n")+"\n")
			_, recorder := obs.Test(t)
			got, err := ReadMeta(path, testCase.engine)
			if err != nil {
				t.Fatalf("ReadMeta(%s) error = %v", path, err)
			}
			got.SizeBytes, got.ModifiedUnixNS = 0, 0
			if got != testCase.want {
				t.Fatalf("ReadMeta(%s) = %+v, want %+v", path, got, testCase.want)
			}
			// A skipped line is a logged loss; a scan that read every line logs none.
			var skippedLogs []string
			for _, record := range recorder.Records() {
				if record.Message == "transcript.meta.lines_skipped" {
					lines, _ := record.Field("rows")
					skippedLogs = append(skippedLogs, fmt.Sprint(lines))
				}
			}
			want := []string(nil)
			if testCase.want.SkippedLines > 0 {
				want = []string{fmt.Sprint(testCase.want.SkippedLines)}
			}
			if !slices.Equal(skippedLogs, want) {
				t.Fatalf("lines_skipped logs = %v, want %v; log %s", skippedLogs, want, recorder.Raw())
			}
		})
	}
}

func TestMetaUsagePresenceDoesNotManufactureZero(t *testing.T) {
	for _, raw := range []string{`{}`, `{"total_tokens":null}`} {
		var meta Meta
		var state metaScanState
		applyMeta(&meta, &state, []byte(
			`{"payload":{"type":"token_count","info":{"last_token_usage":`+raw+`}}}`,
		), "cx")
		if meta.ContextKnown {
			t.Fatalf("absent Codex total became known: %s", raw)
		}
		meta.ContextTokens, meta.ContextKnown = 500, true
		applyMeta(&meta, &state, []byte(
			`{"payload":{"type":"token_count","info":{"last_token_usage":`+raw+`}}}`,
		), "cx")
		if meta.ContextTokens != 500 {
			t.Fatalf("absent total overwrote last measurement: %+v", meta)
		}
	}
	if used, known := usableContext([]byte(
		`{"input_tokens":0,"iterations":[{"type":"advisor_message","input_tokens":177}]}`,
	)); used != 0 || known {
		t.Fatalf("advisor-only response became executor occupancy: %d/%v", used, known)
	}
	for _, raw := range []string{
		`{"input_tokens":0}`,
		`{"input_tokens":0,"output_tokens":12}`,
		`{"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":3}`,
	} {
		if used, known := usableContext([]byte(raw)); used != 0 || known {
			t.Fatalf("zero-context usage %s became a measurement: %d/%v", raw, used, known)
		}
	}
	// Whatever record carries it, a zero context leaves the last measurement standing.
	for _, line := range []string{
		`{"type":"assistant","message":{"id":"msg_hook_1","model":"claude-opus-5-5","usage":{"input_tokens":0,"output_tokens":40}}}`,
		`{"type":"assistant","message":{"id":"msg_new","model":"claude-opus-5-5","usage":{"input_tokens":0,"cache_read_input_tokens":0}}}`,
	} {
		meta := Meta{Model: "claude-opus-5-5", ContextTokens: 135076, ContextKnown: true}
		state := metaScanState{claudeUsageSeen: true, claudeUsageID: "msg_real"}
		applyMeta(&meta, &state, []byte(line), "cc")
		if meta.ContextTokens != 135076 || !meta.ContextKnown {
			t.Fatalf("zero-context record overwrote the measurement 135076: got %d/%v from %s",
				meta.ContextTokens, meta.ContextKnown, line)
		}
	}
	codex := Meta{ContextTokens: 500, ContextKnown: true}
	var codexState metaScanState
	applyMeta(&codex, &codexState, []byte(
		`{"payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":0}}}}`,
	), "cx")
	if codex.ContextTokens != 500 || !codex.ContextKnown {
		t.Fatalf("zero Codex total overwrote the measurement 500: got %d/%v", codex.ContextTokens, codex.ContextKnown)
	}
}

func TestCodexContextPercentUsesLastWindowNotLifetimeTotal(t *testing.T) {
	path := writeTranscript(
		t,
		"rollout.jsonl",
		`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":155000},"total_token_usage":{"total_tokens":155000000},"model_context_window":272000}}}`+"\n",
	)
	meta, err := ReadMeta(path, "cx")
	if err != nil {
		t.Fatalf("ReadMeta() error = %v", err)
	}
	if meta.ContextTokens != 155000 {
		t.Fatalf("context tokens = %d, want current-window 155000", meta.ContextTokens)
	}
	if percent := meta.ContextPercent(); percent < 56.9 || percent > 57.0 {
		t.Fatalf("context percent = %f, want ~56.99", percent)
	}
	if percent := (Meta{ContextTokens: 155000000, ContextWindow: 272000}).ContextPercent(); percent != 100 {
		t.Fatalf("defensive context-percent cap = %f, want 100", percent)
	}
}

// TestParseCodexSkipsAgentMessageEventPairedWithResponseItem pins the shape
// internal/mockengine/codex.go's recordAssistant writes (and real Codex
// rollouts carry too): a response_item message AND an event_msg agent_message
// for the same turn. internal/index/codex.go treats the response_item as the
// one canonical record for a turn already paired with an event — a reader
// that also counts the event_msg reports the same reply twice.
func TestParseCodexSkipsAgentMessageEventPairedWithResponseItem(t *testing.T) {
	path := writeTranscript(
		t,
		"rollout.jsonl",
		`{"timestamp":"t1","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"read the report"}]}}`+"\n"+
			`{"timestamp":"t2","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"the report is clean"}]}}`+"\n"+
			`{"timestamp":"t3","type":"event_msg","payload":{"type":"agent_message","message":"the report is clean"}}`+"\n",
	)
	entries, _, err := Tail(context.Background(), path, "cx", 100, 0)
	if err != nil {
		t.Fatalf("Tail() error = %v", err)
	}
	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, Condensed(entry))
	}
	want := []string{"U read the report", "A the report is clean"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("entries\n got: %v\nwant: %v (agent_message event double-counted the reply)", got, want)
	}
}

// A Codex rollout's newest turn record says whether its turn is still running:
// assistant commentary between tool calls never ends one.
func TestReadMetaFollowsTheNewestCodexTurnRecord(t *testing.T) {
	const (
		started    = `{"type":"event_msg","payload":{"type":"task_started","turn_id":"turn-1"}}`
		completed  = `{"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-1","last_agent_message":null}}`
		aborted    = `{"type":"event_msg","payload":{"type":"turn_aborted","turn_id":"turn-1","reason":"interrupted"}}`
		prompt     = `{"type":"event_msg","payload":{"type":"user_message","message":"go"}}`
		commentary = `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"running the tests next"}]}}`
	)
	for _, testCase := range []struct {
		name  string
		lines []string
		want  CodexTurnState
	}{
		{"no turn record", []string{prompt, commentary}, CodexTurnUnrecorded},
		{"commentary mid-turn", []string{started, prompt, commentary}, CodexTurnOpen},
		{"task_complete", []string{started, prompt, commentary, completed}, CodexTurnEnded},
		{"turn_aborted", []string{started, prompt, aborted}, CodexTurnEnded},
		{"a prompt after the turn ended", []string{started, completed, prompt}, CodexTurnOpen},
		{"the next turn started", []string{started, completed, started, commentary}, CodexTurnOpen},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			path := writeTranscript(t, "rollout.jsonl", strings.Join(testCase.lines, "\n")+"\n")
			meta, err := ReadMeta(path, "cx")
			if err != nil {
				t.Fatalf("ReadMeta() error = %v", err)
			}
			if meta.CodexTurn != testCase.want {
				t.Fatalf("CodexTurn = %d, want %d", meta.CodexTurn, testCase.want)
			}
		})
	}
}

// TestContentListsReadEachBlockOnItsOwn: Visible and the tool-call reader
// decode content through DecodeContent, so one odd element never hides its
// siblings (INTENDED: a list holding one used to read as empty).
func TestContentListsReadEachBlockOnItsOwn(t *testing.T) {
	if got := Visible(json.RawMessage(`[{"type":"text","text":"kept"},7,{"type":"text","text":5}]`)); got != "kept" {
		t.Errorf("Visible = %q, want kept", got)
	}
	if got := Visible(
		json.RawMessage(`"<system-reminder>a</system-reminder>\n<system-reminder>b</system-reminder>\nreal prompt"`),
	); got != "real prompt" {
		t.Errorf("Visible of a reminder-led string = %q, want %q", got, "real prompt")
	}
	if got := Visible(json.RawMessage(`"<system-reminder>never closed"`)); got != "" {
		t.Errorf("Visible of an unclosed reminder = %q, want empty", got)
	}
	entry, ok := toolCall(
		json.RawMessage(`[5,{"type":"tool_use","name":7},{"type":"tool_use","name":"Read","input":{"a":1}}]`),
	)
	if !ok || entry.Tool != "Read" || entry.Input != `{"a":1}` {
		t.Errorf("toolCall = %+v, %t; want the Read call", entry, ok)
	}
}

// A complete line that is no JSON costs itself and is logged with its count;
// the entries around it still read, and a torn last line (no newline yet, a
// write in flight) is no loss to log.
func TestAMalformedCompleteLineIsLoggedAndTheLinesAroundItRead(t *testing.T) {
	good := `{"type":"user","timestamp":"t1","message":{"role":"user","content":"ship the fix"}}` + "\n"
	path := writeTranscript(t, "garbled.jsonl", good+"{not json\n\n"+good+`{"type":"user","timest`)
	reads := map[string]func() ([]Entry, error){
		"All": func() ([]Entry, error) { return All(context.Background(), path, "cc") },
		"Tail": func() ([]Entry, error) {
			entries, _, err := Tail(context.Background(), path, "cc", 10, 0)
			return entries, err
		},
		"From": func() ([]Entry, error) {
			entries, _, err := From(context.Background(), path, "cc", 0)
			return entries, err
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			_, recorder := obs.Test(t)
			entries, err := read()
			if err != nil || len(entries) != 2 {
				t.Fatalf("%s(%s) = %d entries, error %v; want the 2 readable ones", name, path, len(entries), err)
			}
			var logged []string
			for _, record := range recorder.Records() {
				if record.Message == "transcript.lines_malformed" {
					rows, _ := record.Field("rows")
					logged = append(logged, fmt.Sprint(rows))
				}
			}
			if !slices.Equal(logged, []string{"1"}) {
				t.Fatalf("lines_malformed logs = %v, want [1]; log %s", logged, recorder.Raw())
			}
		})
	}
}
