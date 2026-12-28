package config

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// The v0.82 top-level reader is frozen here; nested Claude compatibility has
// its separate historical-key assertion in claude_prefs_test.go.
func TestDefaultConfigDecodesWithPreviousTopLevelSchema(t *testing.T) {
	body, err := MarshalDefault(t.TempDir(), nil)
	must(t, err)
	var previous struct {
		Version  *int          `json:"version"`
		Theme    *string       `json:"theme"`
		State    *rawState     `json:"state"`
		Accounts *[]rawAccount `json:"accounts"`
		Claude   *rawClaude    `json:"claude"`
		Codex    *rawCodex     `json:"codex"`
		OpenCode *rawOpenCode  `json:"opencode"`
		Tmux     *rawTmux      `json:"tmux"`
		NameSync *rawNameSync  `json:"nameSync"`
		Doctor   *rawDoctor    `json:"doctor"`
		MCP      *rawMCP       `json:"mcp"`
		Log      *rawLog       `json:"log"`
		Ask      *rawAsk       `json:"ask"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&previous); err != nil {
		t.Fatalf("default file rejected by previous strict schema: %v", err)
	}
}

func TestChatSummaryIncludesResolvedTabStatus(t *testing.T) {
	for _, mode := range []string{"emoji", "text", "off"} {
		got := loadBody(t, t.TempDir(), `{"version":2,"chat":{"herdrTabStatus":"`+mode+`"}}`)
		if want := "config chat.herdrTabStatus=" + mode + " (file)\n"; !strings.Contains(got.ChatSummary(), want) {
			t.Fatalf("summary=%q, want %q", got.ChatSummary(), want)
		}
	}
	got := Defaults(t.TempDir(), nil)
	wantEqual(
		t,
		"default summary",
		got.ChatSummary(),
		"config chat.backend=auto (default)\nconfig chat.herdrTabStatus=emoji (default)\nconfig chat.memoryLimitGB=off (default)\n",
	)
	limited := loadBody(t, t.TempDir(), `{"version":2,"chat":{"memoryLimitGB":12}}`)
	wantEqual(
		t,
		"limited summary",
		limited.ChatSummary(),
		"config chat.backend=auto (default)\nconfig chat.herdrTabStatus=emoji (default)\nconfig chat.memoryLimitGB=12 (file)\n",
	)
}

func TestChatBackendConfiguration(t *testing.T) {
	for _, tc := range []struct{ name, content, want string }{
		{"default", `{"version":2}`, "auto"},
		{"auto", `{"version":2,"chat":{"backend":"auto"}}`, "auto"},
		{"tmux", `{"version":2,"chat":{"backend":"tmux"}}`, "tmux"},
		{"herdr", `{"version":2,"chat":{"backend":"herdr"}}`, "herdr"},
		{"unknown", `{"version":2,"chat":{"backend":"other"}}`, ""},
		{"empty", `{"version":2,"chat":{"backend":""}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			got, err := Load(writeConfig(t, tc.content), home, nil)
			if tc.want == "" {
				if err == nil || !strings.Contains(err.Error(), "chat.backend") {
					t.Fatalf("Load() error = %v, want chat.backend rejection", err)
				}
				return
			}
			must(t, err)
			wantEqual(t, "chat.backend", got.Chat.Backend, tc.want)
			data, err := Marshal(got, false)
			must(t, err)
			roundtrip := loadBody(t, home, string(data))
			wantEqual(t, "roundtrip chat.backend", roundtrip.Chat.Backend, tc.want)
			wantEqual(t, "roundtrip source", roundtrip.Source("chat.backend"), got.Source("chat.backend"))
		})
	}
}

// An old file that still sets a retired chat key loads, and is written back without it.
func TestRetiredChatKeysAreReadAndDropped(t *testing.T) {
	got := loadBody(t, t.TempDir(),
		`{"version":2,"chat":{"backend":"tmux","router":"crosschat","crosschat_bin":null,"herdrTabPriority":[]}}`)
	data, err := Marshal(got, false)
	must(t, err)
	var written struct {
		Chat map[string]any `json:"chat"`
	}
	must(t, json.Unmarshal(data, &written))
	wantEqual(t, "written chat section", written.Chat, map[string]any{"backend": "tmux"})
}
