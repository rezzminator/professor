package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The v0.82 top-level reader is frozen here; nested Claude compatibility has
// its separate historical-key assertion in claude_prefs_test.go.
func TestDefaultConfigDecodesWithPreviousTopLevelSchema(t *testing.T) {
	body, err := MarshalDefault(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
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
		path := filepath.Join(t.TempDir(), FileName)
		if err := os.WriteFile(path, []byte(`{"version":2,"chat":{"herdrTabStatus":"`+mode+`"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path, t.TempDir(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if want := "config chat.herdrTabStatus=" + mode + " (file)\n"; !strings.Contains(got.ChatSummary(), want) {
			t.Fatalf("summary=%q, want %q", got.ChatSummary(), want)
		}
	}
	got := Defaults(t.TempDir(), nil)
	if got.ChatSummary() != `config chat.backend=auto (default)
config chat.herdrTabStatus=emoji (default)
config chat.router=pfm (default)
config chat.crosschat_bin= (default)
` {
		t.Fatalf("default tab status/source missing: %q", got.ChatSummary())
	}
}

func TestChatBackendConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name, content, want string
		invalid             bool
	}{
		{name: "default", content: `{"version":2}`, want: "auto"},
		{name: "auto", content: `{"version":2,"chat":{"backend":"auto"}}`, want: "auto"},
		{name: "tmux", content: `{"version":2,"chat":{"backend":"tmux"}}`, want: "tmux"},
		{name: "herdr", content: `{"version":2,"chat":{"backend":"herdr"}}`, want: "herdr"},
		{name: "unknown", content: `{"version":2,"chat":{"backend":"other"}}`, invalid: true},
		{name: "empty", content: `{"version":2,"chat":{"backend":""}}`, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(t.TempDir(), FileName)
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := Load(path, home, nil)
			if tc.invalid {
				if err == nil || !strings.Contains(err.Error(), "chat.backend") {
					t.Fatalf("Load() error = %v, want chat.backend rejection", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Chat.Backend != tc.want {
				t.Fatalf("chat.backend = %q, want %q", got.Chat.Backend, tc.want)
			}
			data, err := Marshal(got, false)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			roundtrip, err := Load(path, home, nil)
			if err != nil {
				t.Fatal(err)
			}
			if roundtrip.Chat.Backend != tc.want || roundtrip.Source("chat.backend") != got.Source("chat.backend") {
				t.Fatalf("roundtrip chat.backend = %q, want %q", roundtrip.Chat.Backend, tc.want)
			}
		})
	}
}

func TestChatRouterConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name, content, wantRouter, wantBin, wantChat, wantErr string
	}{
		{name: "default", content: `{"version":2}`, wantRouter: "pfm"},
		{
			name: "crosschat", content: `{"version":2,"chat":{"router":"crosschat","crosschat_bin":"/opt/cc"}}`,
			wantRouter: "crosschat", wantBin: "/opt/cc", wantChat: `{"crosschat_bin":"/opt/cc","router":"crosschat"}`,
		},
		{
			name: "binary alone", content: `{"version":2,"chat":{"crosschat_bin":"/opt/cc"}}`,
			wantRouter: "pfm", wantBin: "/opt/cc", wantChat: `{"crosschat_bin":"/opt/cc"}`,
		},
		{
			name: "pfm named", content: `{"version":2,"chat":{"router":"pfm"}}`, wantRouter: "pfm",
			wantChat: `{"router":"pfm"}`,
		},
		{
			name: "unknown", content: `{"version":2,"chat":{"router":"herdr"}}`,
			wantErr: "chat.router must be pfm or crosschat",
		},
		{name: "empty", content: `{"version":2,"chat":{"router":""}}`, wantErr: "chat.router must be pfm or crosschat"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(t.TempDir(), FileName)
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := Load(path, home, nil)
			if tc.wantErr != "" {
				if want := "config " + path + ": " + tc.wantErr; err == nil || err.Error() != want {
					t.Fatalf("Load() error = %v, want %q", err, want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Chat.Router != tc.wantRouter || got.Chat.CrosschatBin != tc.wantBin {
				t.Fatalf(
					"chat router = %q bin %q, want %q %q",
					got.Chat.Router,
					got.Chat.CrosschatBin,
					tc.wantRouter,
					tc.wantBin,
				)
			}
			data, err := Marshal(got, false)
			if err != nil {
				t.Fatal(err)
			}
			var written struct {
				Chat json.RawMessage `json:"chat"`
			}
			if err := json.Unmarshal(data, &written); err != nil {
				t.Fatal(err)
			}
			var compact bytes.Buffer
			if len(written.Chat) > 0 {
				if err := json.Compact(&compact, written.Chat); err != nil {
					t.Fatal(err)
				}
			}
			if compact.String() != tc.wantChat {
				t.Fatalf("written chat section = %s, want %s (file %s)", compact.String(), tc.wantChat, data)
			}
		})
	}
}
