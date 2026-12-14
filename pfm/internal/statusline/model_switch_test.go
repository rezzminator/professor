package statusline

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// parseModelSwitch reads the plugin's file into nothing, a pending switch or an
// active one; a torn write is read once more; a file or part of the wrong shape
// is an error.
func TestParseModelSwitch(t *testing.T) {
	for _, test := range []struct {
		name    string
		reads   []string
		state   bool // the file is state.json, not model-switch.json
		readErr error
		want    modelSwitch
		wantErr string
	}{
		{name: "absent", readErr: os.ErrNotExist, want: modelSwitch{}},
		{name: "empty object", reads: []string{`{}`}, want: modelSwitch{}},
		{name: "forks alone", reads: []string{`{"forks":{"a":1}}`}, want: modelSwitch{}},
		{name: "null parts", reads: []string{`{"pending":null,"active":null}`}, want: modelSwitch{}},
		{name: "pending", reads: []string{`{"pending":{"model":"sonnet","from":"claude-opus-5-5"}}`}, want: modelSwitch{kind: modelSwitchPending, model: "sonnet", from: "claude-opus-5-5"}},
		{name: "pending armed without from", reads: []string{`{"pending":{"model":"sonnet"},"armed":true,"forks":{}}`}, want: modelSwitch{kind: modelSwitchPending, model: "sonnet"}},
		{name: "active not took", reads: []string{`{"active":{"model":"sonnet","from":"claude-opus-5-5","took":false}}`}, want: modelSwitch{kind: modelSwitchActive, model: "sonnet", from: "claude-opus-5-5"}},
		{name: "active took without answered", reads: []string{`{"active":{"model":"sonnet","from":"claude-opus-5-5","took":true}}`}, want: modelSwitch{kind: modelSwitchActive, model: "sonnet", from: "claude-opus-5-5", took: true}},
		{name: "active took with answered", reads: []string{`{"active":{"model":"sonnet","from":"claude-opus-5-5","took":true,"answered":"claude-sonnet-5-5"}}`}, want: modelSwitch{kind: modelSwitchActive, model: "sonnet", from: "claude-opus-5-5", took: true, answered: "claude-sonnet-5-5"}},
		{name: "active keeps the pending beside it", reads: []string{`{"pending":{"model":"haiku"},"active":{"model":"sonnet","from":"claude-opus-5-5","took":false}}`}, want: modelSwitch{kind: modelSwitchActive, model: "sonnet", from: "claude-opus-5-5", pendingModel: "haiku"}},
		{name: "pending with from beside active", reads: []string{`{"pending":{"model":"fable","from":"claude-fable-5-2","armed":true},"active":{"model":"opus","from":"claude-fable-5-2","took":true,"answered":"claude-opus-5-5"}}`}, want: modelSwitch{kind: modelSwitchActive, model: "opus", from: "claude-fable-5-2", took: true, answered: "claude-opus-5-5", pendingModel: "fable", pendingFrom: "claude-fable-5-2"}},
		{name: "was read", reads: []string{`{"active":{"model":"fable","from":"claude-fable-5-2","was":"claude-opus-5-5"}}`}, want: modelSwitch{kind: modelSwitchActive, model: "fable", from: "claude-fable-5-2", was: "claude-opus-5-5"}},
		{name: "was null", reads: []string{`{"active":{"model":"fable","from":"claude-fable-5-2","was":null}}`}, want: modelSwitch{kind: modelSwitchActive, model: "fable", from: "claude-fable-5-2"}},
		{name: "was empty", reads: []string{`{"active":{"model":"fable","from":"claude-fable-5-2","was":""}}`}, want: modelSwitch{kind: modelSwitchActive, model: "fable", from: "claude-fable-5-2"}},
		{name: "was a number", reads: []string{`{"active":{"model":"f","from":"g","was":5}}`, `{"active":{"model":"f","from":"g","was":5}}`}, wantErr: `parse "{\"active\":{\"model\":\"f\",\"from\":\"g\",\"was\":5}}": json: cannot unmarshal number into Go struct field modelSwitchRecord.active.was of type string`},
		{name: "pending without model beside a valid active", reads: []string{`{"pending":{"from":"x"},"active":{"model":"sonnet","from":"claude-opus-5-5"}}`}, wantErr: "pending switch without a model"},
		{name: "torn then whole", reads: []string{`{"pending":{"mod`, `{"pending":{"model":"sonnet"}}`}, want: modelSwitch{kind: modelSwitchPending, model: "sonnet"}},
		{name: "torn twice", reads: []string{`{"pend`, `{"pend`}, wantErr: `parse "{\"pend": unexpected end of JSON input`},
		{name: "not an object", reads: []string{`[]`, `[]`}, wantErr: `parse "[]": json: cannot unmarshal array into Go value of type statusline.modelSwitchRecord`},
		{name: "pending a string", reads: []string{`{"pending":"sonnet"}`, `{"pending":"sonnet"}`}, wantErr: `parse "{\"pending\":\"sonnet\"}": json: cannot unmarshal string into Go struct field modelSwitchRecord.pending of type struct { Model *string "json:\"model\""; From *string "json:\"from\"" }`},
		{name: "pending without model", reads: []string{`{"pending":{"from":"x"}}`}, wantErr: "pending switch without a model"},
		{name: "pending with an empty model", reads: []string{`{"pending":{"model":""}}`}, wantErr: "pending switch without a model"},
		{name: "active without from", reads: []string{`{"active":{"model":"sonnet","took":true}}`}, wantErr: "active switch without a model and a from"},
		{name: "took a string", reads: []string{`{"active":{"model":"s","from":"f","took":"yes"}}`, `{"active":{"model":"s","from":"f","took":"yes"}}`}, wantErr: `parse "{\"active\":{\"model\":\"s\",\"from\":\"f\",\"took\":\"yes\"}}": json: cannot unmarshal string into Go struct field modelSwitchRecord.active.took of type bool`},
		{name: "state.json holds the switch under modelSwitch", state: true, reads: []string{`{"floor":1,"modelSwitch":{"active":{"model":"sonnet","from":"claude-opus-5-5","took":true,"answered":"claude-sonnet-5-5"}},"kept":[]}`}, want: modelSwitch{kind: modelSwitchActive, model: "sonnet", from: "claude-opus-5-5", took: true, answered: "claude-sonnet-5-5"}},
		{name: "state.json without the key", state: true, reads: []string{`{"floor":1,"kept":[]}`}, want: modelSwitch{}},
		{name: "state.json with a null key", state: true, reads: []string{`{"modelSwitch":null}`}, want: modelSwitch{}},
		{name: "state.json ignores a top-level switch", state: true, reads: []string{`{"active":{"model":"sonnet","from":"claude-opus-5-5"}}`}, want: modelSwitch{}},
		{name: "unreadable", readErr: errors.New("boom"), wantErr: "read: boom"},
	} {
		t.Run(test.name, func(t *testing.T) {
			call := 0
			got := parseModelSwitch("/p", !test.state, func(string) ([]byte, error) {
				if test.readErr != nil {
					return nil, test.readErr
				}
				raw := test.reads[min(call, len(test.reads)-1)]
				call++
				return []byte(raw), nil
			})
			gotErr := ""
			if got.err != nil {
				gotErr = got.err.Error()
			}
			if gotErr != test.wantErr {
				t.Fatalf("error = %q, want %q", gotErr, test.wantErr)
			}
			got.err = nil
			if got != test.want {
				t.Errorf("= %+v, want %+v", got, test.want)
			}
		})
	}
}

// Two ids name one model once a bracketed marker and a -YYYYMMDD date are dropped.
func TestSameModelID(t *testing.T) {
	for _, test := range []struct {
		a, b string
		want bool
	}{
		{"claude-opus-5-5", "claude-opus-5-5", true},
		{"claude-opus-5-5[1m]", "claude-opus-5-5", true},
		{"claude-haiku-4-5-20251001", "claude-haiku-4-5", true},
		{"claude-haiku-4-5-20251001[1m]", "claude-haiku-4-5-20251001", true},
		{"claude-opus-5-5[200k]", "claude-opus-5-5", true},
		{"claude-opus-5-5", "claude-sonnet-5-5", false},
		{"claude-opus-5", "claude-opus-5-5", false},
		{"claude-haiku-4-5-2025100", "claude-haiku-4-5", false},
	} {
		if got := sameModelID(test.a, test.b); got != test.want {
			t.Errorf("sameModelID(%q, %q) = %v, want %v", test.a, test.b, got, test.want)
		}
	}
}

// The status line's model block under every state of the switch file, read
// from a real file at the plugin's path: the effective model, the pending
// arrow, a void switch, and a broken file's one warn line.
func TestModelBlockFollowsTheModelSwitch(t *testing.T) {
	const opus, sonnet = "claude-opus-5-5", "claude-sonnet-5-5"
	active := func(from, tail string) string {
		return `{"active":{"model":"sonnet","from":"` + from + `","took":true` + tail + `}}`
	}
	for _, test := range []struct {
		name, model, file, want, warn string
		state                         bool // file is state.json, not the legacy model-switch.json
	}{
		{name: "no file", model: opus, want: "◆ Opus 5.5"},
		{name: "empty object", model: opus, file: `{}`, want: "◆ Opus 5.5"},
		{name: "pending without from", model: opus, file: `{"pending":{"model":"sonnet"}}`, want: "◆ Opus 5.5 → Sonnet"},
		{name: "pending from Claude Code's model", model: opus + "[1m]", file: `{"pending":{"model":"sonnet","from":"` + opus + `"},"armed":true}`, want: "◆ Opus 5.5 → Sonnet"},
		{name: "pending from another model is void", model: opus, file: `{"pending":{"model":"sonnet","from":"claude-haiku-4-5"}}`, want: "◆ Opus 5.5"},
		{name: "active not took", model: opus, file: `{"active":{"model":"sonnet","from":"` + opus + `","took":false}}`, want: "◆ Opus 5.5 → Sonnet"},
		{name: "active not took, user picked another model", model: "claude-haiku-4-5", file: `{"active":{"model":"sonnet","from":"` + opus + `"}}`, want: "◆ Opus 5.5"},
		{name: "active took with answered", model: opus, file: active(opus, `,"answered":"`+sonnet+`"`), want: "◇ Sonnet 5.5"},
		{name: "active took without answered", model: opus, file: active(opus, ""), want: "◇ Sonnet"},
		{name: "active took with answered, pending from Claude Code's model", model: "claude-fable-5-2", file: `{"active":{"model":"opus","from":"claude-fable-5-2","took":true,"answered":"` + opus + `"},"pending":{"model":"fable","from":"claude-fable-5-2","armed":true}}`, want: "◆ Opus 5.5 → Fable"},
		{name: "active took, pending without from", model: opus, file: active(opus, `,"answered":"`+sonnet+`"`)[:len(active(opus, `,"answered":"`+sonnet+`"`))-1] + `,"pending":{"model":"haiku"}}`, want: "◇ Sonnet 5.5 → Haiku"},
		{name: "active took, pending from another model", model: opus, file: active(opus, `,"answered":"`+sonnet+`"`)[:len(active(opus, `,"answered":"`+sonnet+`"`))-1] + `,"pending":{"model":"haiku","from":"claude-haiku-4-5"}}`, want: "◇ Sonnet 5.5"},
		{name: "active not took with was, pending waiting", model: "claude-fable-5-2", file: `{"active":{"model":"fable","from":"claude-fable-5-2","was":"claude-opus-5-5"},"pending":{"model":"haiku"}}`, want: "◆ Opus 5.5 → Fable"},
		{name: "active not took with a bare was", model: "claude-fable-5-2", file: `{"active":{"model":"fable","from":"claude-fable-5-2","was":"sonnet"}}`, want: "◇ Sonnet → Fable"},
		{name: "active not took, pending, no was", model: opus, file: `{"active":{"model":"sonnet","from":"` + opus + `"},"pending":{"model":"haiku"}}`, want: "◆ Opus 5.5 → Sonnet"},
		{name: "active from another model hides the pending", model: "claude-haiku-4-5", file: active(opus, `,"answered":"`+sonnet+`"`)[:len(active(opus, `,"answered":"`+sonnet+`"`))-1] + `,"pending":{"model":"fable"}}`, want: "◆ Opus 5.5"},
		{name: "active took, user picked another model", model: "claude-haiku-4-5", file: active(opus, `,"answered":"`+sonnet+`"`), want: "◆ Opus 5.5"},
		{
			name: "state.json in the plugin's layout", model: opus, state: true, want: "◇ Sonnet 5.5",
			file: `{"floor":1200,"settled":{"at":3},"rounds":[{"n":1}],"modelSwitch":{"active":{"model":"sonnet","from":"` + opus + `","took":true,"answered":"` + sonnet + `"}},"kept":["a"]}`,
		},
		{name: "state.json without modelSwitch", model: opus, state: true, file: `{"floor":1200,"settled":{},"rounds":[],"kept":[]}`, want: "◆ Opus 5.5"},
		{
			name: "state.json over 64 KB", model: opus, state: true, want: "◇ Sonnet 5.5",
			file: `{"modelSwitch":{"active":{"model":"sonnet","from":"` + opus + `","took":true,"answered":"` + sonnet + `"}},"kept":["` + strings.Repeat("x", 90<<10) + `"]}`,
		},
		{
			name: "state.json over 4 MB", model: opus, state: true, want: "◆ Opus 5.5",
			file: `{"modelSwitch":{"active":{"model":"sonnet","from":"` + opus + `","took":true,"answered":"` + sonnet + `"}},"kept":["` + strings.Repeat("x", 4<<20) + `"]}`,
			warn: `statusline: model switch {home}/.local/state/forward-compaction/professor/sess-1/state.json (model shows Claude Code's): read: larger than 4194304 bytes` + "\n",
		},
		{name: "empty model id", model: "", file: `{"pending":{"model":"sonnet"}}`, want: "◆ Opus 5.5"},
		{
			name: "wrong-shaped part", model: opus, file: `{"active":{"model":7,"from":"` + opus + `"}}`, want: "◆ Opus 5.5",
			warn: `statusline: model switch {home}/.local/state/forward-compaction/professor/sess-1/model-switch.json (model shows Claude Code's): parse "{\"active\":{\"model\":7,\"from\":\"claude-opus-5-5\"}}": json: cannot unmarshal number into Go struct field modelSwitchRecord.active.model of type string` + "\n",
		},
		{
			name: "torn file", model: opus, file: `{"act`, want: "◆ Opus 5.5",
			warn: `statusline: model switch {home}/.local/state/forward-compaction/professor/sess-1/model-switch.json (model shows Claude Code's): parse "{\"act": unexpected end of JSON input` + "\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			if err := os.MkdirAll(filepath.Join(home, "tmux"), 0o700); err != nil {
				t.Fatal(err)
			}
			if test.file != "" {
				folder := filepath.Join(home, ".local", "state", "forward-compaction", "professor", "sess-1")
				path := filepath.Join(folder, "model-switch.json")
				if test.state {
					path = filepath.Join(folder, "state.json")
				}
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(test.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			line, warn := renderSwitchLine(t, home, `{"model":{"id":"`+test.model+`","display_name":"Opus 5.5"},`+
				`"workspace":{"current_dir":"/work/sample"},"session_id":"sess-1"}`)
			if got := strings.SplitN(line, "·", 2)[0]; got != test.want {
				t.Errorf("model block = %q, want %q", got, test.want)
			}
			if got := strings.ReplaceAll(warn, home, "{home}"); got != test.warn {
				t.Errorf("warn = %q, want %q", got, test.warn)
			}
		})
	}
}

// The gauge follows the answering model: Claude Code names the model it was
// asked for, the transcript's reply came from the one that answered, and the
// switch file joins them, so the context reading shows instead of "?".
func TestGaugeFollowsTheAnsweringModel(t *testing.T) {
	home := t.TempDir()
	transcript := filepath.Join(home, "sess-1.jsonl")
	body := `{"type":"assistant","message":{"model":"claude-sonnet-5-5","usage":{"input_tokens":1000,"cache_read_input_tokens":199000}}}` + "\n"
	if err := os.WriteFile(transcript, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".local", "state", "forward-compaction", "professor", "sess-1", "model-switch.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	payload := `{"model":{"id":"claude-opus-5-5","display_name":"Opus 5.5"},"workspace":{"current_dir":"/work/sample"},` +
		`"session_id":"sess-1","transcript_path":"` + transcript + `",` +
		`"context_window":{"context_window_size":1000000,"used_percentage":0,"current_usage":{"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}`
	gauge := func() string {
		out := renderSwitchFull(t, home, payload)
		return strings.SplitN(out, "\n", 3)[1]
	}
	before := gauge()
	if err := os.WriteFile(
		path,
		[]byte(`{"active":{"model":"sonnet","from":"claude-opus-5-5","took":true,"answered":"claude-sonnet-5-5"}}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	after := gauge()
	const wantBefore = "🟢 ▱▱▱▱▱▱▱▱ ················ ?%      ?/1.0M │ ⏳ 0s │ Σ $? · 200.0K in · 0 out · 0 tools"
	const wantAfter = "🟢 ▰▰▱▱▱▱▱▱ ··············· 20% 200.0K/1.0M │ ⏳ 0s │ Σ $? · 200.0K in · 0 out · 0 tools"
	if before != wantBefore {
		t.Errorf("gauge without the switch = %q, want %q", before, wantBefore)
	}
	if after != wantAfter {
		t.Errorf("gauge with the switch = %q, want %q", after, wantAfter)
	}
}

func renderSwitchFull(t *testing.T, home, payload string) string {
	t.Helper()
	var warn bytes.Buffer
	text, err := Render(context.Background(), []byte(payload), Runtime{
		Now:      func() time.Time { return time.Unix(1_786_838_400, 0) },
		Home:     home,
		CacheDir: filepath.Join(home, "cache"),
		TmuxDir:  filepath.Join(home, "tmux"),
		ProcRoot: filepath.Join(home, "proc"),
		Columns:  120,
		UID:      1000,
		Env:      map[string]string{},
		Command:  quietRunner{},
		Warn:     &warn,
	})
	if err != nil {
		t.Fatal(err)
	}
	renderSwitchWarn = warn.String()
	return styleANSI.ReplaceAllString(text, "")
}

// renderSwitchWarn is the warn text of the last renderSwitchFull call.
var renderSwitchWarn string

func renderSwitchLine(t *testing.T, home, payload string) (string, string) {
	t.Helper()
	out := renderSwitchFull(t, home, payload)
	return strings.SplitN(out, "\n", 2)[0], renderSwitchWarn
}
