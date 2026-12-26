package config

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// claudeKeyRow is one machine file and what a machine-wide claude key reads from it.
type claudeKeyRow struct {
	name, content string
	want          any
	source        Source
	err           string
}

// testClaudeKey loads every row and reads the key at the machine and account scope; with a
// marshalKey it is written back exactly when the file set it.
func testClaudeKey(t *testing.T, key, marshalKey string, field func(Claude) any, rows []claudeKeyRow) {
	t.Helper()
	home := t.TempDir()
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			path := writeConfig(t, row.content)
			loaded, err := Load(path, home, nil)
			if row.err != "" {
				wantEqual(t, "error", errText(err), "config "+path+": "+row.err)
				return
			}
			must(t, err)
			want := row.want
			if text, ok := want.(string); ok {
				want = strings.ReplaceAll(text, "{home}", home)
			}
			wantEqual(t, key, field(loaded.Claude), want)
			wantEqual(t, key+" of account 1", field(loaded.EffectiveClaude(1)), want)
			wantEqual(t, key+" source", loaded.Source(key), row.source)
			if marshalKey == "" {
				return
			}
			got, written := writtenClaude(t, loaded)[marshalKey]
			wantEqual(t, marshalKey+" written", written, row.source == SourceFile)
			if written {
				wantEqual(t, marshalKey+" written value", got, want)
			}
		})
	}
}

func accountClaude(prefs string) string {
	return `{"version":2,"accounts":[{"id":1,"configDir":"~/one","claude":{` + prefs + `}}]}`
}

func TestClaudePluginCheckoutRoot(t *testing.T) {
	testClaudeKey(t, KeyClaudePluginCheckoutRoot, "pluginCheckoutRoot",
		func(c Claude) any { return c.PluginCheckoutRoot }, []claudeKeyRow{
			{
				"under home",
				`{"version":2,"claude":{"pluginCheckoutRoot":"~/src/plugins"}}`,
				"{home}/src/plugins",
				SourceFile,
				"",
			},
			{
				"absolute, cleaned",
				`{"version":2,"claude":{"pluginCheckoutRoot":"/opt/plugins/"}}`,
				"/opt/plugins",
				SourceFile,
				"",
			},
			{"null", `{"version":2,"claude":{"pluginCheckoutRoot":null}}`, "", SourceDefault, ""},
			{"absent", `{"version":2}`, "", SourceDefault, ""},
			{
				"relative", `{"version":2,"claude":{"pluginCheckoutRoot":"src"}}`, "", "",
				`claude.pluginCheckoutRoot must be absolute or start with ~/ or $HOME/, got "src"`,
			},
			{
				"account value", accountClaude(`"pluginCheckoutRoot":"/opt/plugins"`), "", "",
				"accounts[0].pluginCheckoutRoot is machine-wide: set claude.pluginCheckoutRoot",
			},
		})
}

// Where Professor's plugins come from: release when unset, checkout only when the file says so.
func TestClaudePluginSource(t *testing.T) {
	testClaudeKey(t, KeyClaudePluginSource, "",
		func(c Claude) any { return [2]any{c.PluginSource, c.PluginsFromCheckout()} }, []claudeKeyRow{
			{"absent", `{"version":2}`, [2]any{PluginSourceRelease, false}, SourceDefault, ""},
			{
				"release",
				`{"version":2,"claude":{"pluginSource":"release"}}`,
				[2]any{PluginSourceRelease, false},
				SourceFile,
				"",
			},
			{
				"checkout",
				`{"version":2,"claude":{"pluginSource":"checkout"}}`,
				[2]any{PluginSourceCheckout, true},
				SourceFile,
				"",
			},
			{
				"other case", `{"version":2,"claude":{"pluginSource":"Checkout"}}`, nil, "",
				`claude.pluginSource must be "release" or "checkout", got "Checkout"`,
			},
			{
				"empty", `{"version":2,"claude":{"pluginSource":""}}`, nil, "",
				`claude.pluginSource must be "release" or "checkout", got ""`,
			},
			{
				"account value", accountClaude(`"pluginSource":"checkout"`), nil, "",
				"accounts[0].pluginSource is machine-wide: set claude.pluginSource",
			},
		})
}

// The switch of the per-call cost ledger: on by default.
func TestClaudeCostLedgerSwitch(t *testing.T) {
	testClaudeKey(t, KeyClaudeCostLedger, "costLedger",
		func(c Claude) any { return c.CostLedger }, []claudeKeyRow{
			{"absent", `{"version":2}`, true, SourceDefault, ""},
			{"off", `{"version":2,"claude":{"costLedger":false}}`, false, SourceFile, ""},
			{"on", `{"version":2,"claude":{"costLedger":true}}`, true, SourceFile, ""},
			{
				"account value", accountClaude(`"costLedger":false`), false, "",
				"accounts[0].costLedger is machine-wide: set claude.costLedger",
			},
		})
	for _, def := range Keys() {
		if def.Key == KeyClaudeCostLedger && def.Default != true {
			t.Fatalf("Keys() lists %s default %v, want true", def.Key, def.Default)
		}
	}
}

// v079ClaudeKeys are the claude.* keys a pfm built at v0.79.0 decodes. It reads the machine file
// strictly (DisallowUnknownFields), so a key outside this set makes it refuse the whole file.
var v079ClaudeKeys = map[string]bool{
	"permissionMode": true, "webSearchesPerSession": true, "autoCompactWindow": true, "tmuxTruecolor": true,
	"cleanupPeriodDays": true, "requireManagedCleanup": true, "binary": true, "theme": true, "cache1h": true,
	"nativeCursor": true, "systemPrompt": true, "compactNudge": true, "maxSubagentSpawnDepth": true,
	"maxConcurrentSubagents": true,
}

// releaseClaudeKeys are the claude.* keys added after v0.79.0.
var releaseClaudeKeys = []string{
	"remoteControl",
	"pluginCheckoutRoot",
	"pluginSource",
	"plugins",
	"costLedger",
	"gptAgents",
	"statusLine",
}

// pfm config init writes a file a pfm of the last release still decodes: a claude.* key added
// since stays out of the default file (machine block and account block alike) while it is unset or
// at its default, and a value the user set is written, and survives the round trip, even when it
// equals the default.
func TestMarshalClaudeKeysAddedSinceTheLastReleaseAreWrittenOnlyWhenSet(t *testing.T) {
	type claudeBlocks struct {
		Claude   map[string]any `json:"claude"`
		Accounts []struct {
			Claude map[string]any `json:"claude"`
		} `json:"accounts"`
	}
	home := filepath.Join(t.TempDir(), "home")
	t.Run("the default file", func(t *testing.T) {
		defaults := Defaults(home, nil)
		defaults.Accounts = []Account{{
			ID: 1, ConfigDir: filepath.Join(home, ".cc", "1"),
			Claude: &ClaudePrefs{RemoteControl: true},
		}}
		for name, build := range map[string]func() ([]byte, error){
			"MarshalDefault":                  func() ([]byte, error) { return MarshalDefault(home, nil) },
			"an account block at the default": func() ([]byte, error) { return Marshal(defaults, false) },
		} {
			content, err := build()
			must(t, err)
			var blocks claudeBlocks
			must(t, json.Unmarshal(content, &blocks))
			scopes := []map[string]any{blocks.Claude}
			for _, account := range blocks.Accounts {
				scopes = append(scopes, account.Claude)
			}
			for _, scope := range scopes {
				for key := range scope {
					if !v079ClaudeKeys[key] {
						t.Errorf("%s writes claude.%s, which a v0.79.0 pfm refuses: %s", name, key, content)
					}
				}
			}
		}
	})
	for _, tc := range []struct {
		name, content string
		want          map[string]any
	}{
		{
			"every key set to a non-default",
			`{"version":2,"claude":{"pluginCheckoutRoot":"/opt/plugins","pluginSource":"checkout",` +
				`"plugins":["thinking-harder"],"costLedger":false,"statusLine":"~/bin/quota-statusline"}}`,
			map[string]any{
				"pluginCheckoutRoot": "/opt/plugins", "pluginSource": "checkout",
				"plugins": []any{"thinking-harder"}, "costLedger": false, "statusLine": "~/bin/quota-statusline",
			},
		},
		{
			"keys the user set to their defaults",
			`{"version":2,"claude":{"costLedger":true,"pluginSource":"release",` +
				`"plugins":["cache-live-control","handoff-compaction","thinking-harder","engine-sync"]}}`,
			map[string]any{
				"costLedger": true, "pluginSource": "release",
				"plugins": []any{"cache-live-control", "handoff-compaction", "thinking-harder", "engine-sync"},
			},
		},
		{"an explicitly empty list", `{"version":2,"claude":{"plugins":[]}}`, map[string]any{"plugins": []any{}}},
		{"nothing set", `{"version":2}`, map[string]any{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loaded := loadBody(t, home, tc.content)
			encoded, err := Marshal(loaded, false)
			must(t, err)
			var blocks claudeBlocks
			must(t, json.Unmarshal(encoded, &blocks))
			for _, key := range releaseClaudeKeys {
				got, written := blocks.Claude[key]
				want, wantWritten := tc.want[key]
				if written != wantWritten || !reflect.DeepEqual(got, want) {
					t.Errorf("claude.%s = %#v (written %v), want %#v (written %v)\n%s",
						key, got, written, want, wantWritten, encoded)
				}
			}
			reloaded := loadBody(t, home, string(encoded))
			wantEqual(t, "round trip claude block", reloaded.Claude, loaded.Claude)
			for _, key := range []string{
				KeyClaudePlugins, KeyClaudePluginCheckoutRoot, KeyClaudePluginSource, KeyClaudeCostLedger,
				KeyClaudeStatusLine,
			} {
				wantEqual(t, "round trip source of "+key, reloaded.Source(key), loaded.Source(key))
			}
		})
	}
}

func TestGptAgentsMachineWideOptInAndDefaultOmission(t *testing.T) {
	home := t.TempDir()
	body, err := Marshal(Defaults(home, nil), false)
	if err != nil || strings.Contains(string(body), `"gptAgents"`) {
		t.Fatalf("default gpt key emitted: %s %v", body, err)
	}
	for _, enabled := range []string{"true", "false"} {
		loaded := loadBody(t, home, `{"version":2,"claude":{"gptAgents":`+enabled+`}}`)
		wantEqual(t, "opt-in source", loaded.Source("claude.gptAgents"), SourceFile)
		body, err := Marshal(loaded, false)
		if err != nil || !strings.Contains(string(body), `"gptAgents": `+enabled) {
			t.Fatalf("explicit key lost: %s %v", body, err)
		}
	}
	_, err = Load(writeConfig(t, accountClaude(`"gptAgents":true`)), home, nil)
	if err == nil || !strings.Contains(err.Error(), "machine-wide") {
		t.Fatalf("account opt-in refusal=%v", err)
	}
}

func TestClaudePermissionModeValues(t *testing.T) {
	home := t.TempDir()
	for _, mode := range []string{PermissionBypass, PermissionPrompt, "auto"} {
		loaded := loadBody(t, home, `{"version":2,"claude":{"permissionMode":"`+mode+`"}}`)
		wantEqual(t, "permissionMode", loaded.EffectiveClaude(0).PermissionMode, mode)
	}
	path := writeConfig(t, `{"version":2,"claude":{"permissionMode":"yolo"}}`)
	_, err := Load(path, home, nil)
	wantEqual(t, "junk permissionMode error", errText(err),
		"config "+path+`: claude.permissionMode must be "bypass", "prompted" or "auto", got "yolo"`)
}
