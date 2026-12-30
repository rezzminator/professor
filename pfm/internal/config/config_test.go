package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const credentialsFixture = `{"claudeAiOauth":{"accessToken":"fixture","refreshToken":"fixture"}}`

// ccAccount is the discovered account id of the `.cc/{name}` directory.
func ccAccount(home string, id int, name, emoji string) Account {
	return Account{ID: id, ConfigDir: filepath.Join(home, ".cc", name), Emoji: emoji}
}

// defaultClaude is the loaded claude block, mode and binary apart.
func defaultClaude(mode, binary string) Claude {
	return Claude{
		Plugins:               DefaultClaudePlugins(),
		PermissionMode:        mode,
		Binary:                binary,
		RequireManagedCleanup: true,
		SystemPrompt:          SystemPromptProfessor,
		SystemPromptDefault:   true,
		Cache1H:               true,
		RemoteControl:         true,
		CostLedger:            true,
		PluginSource:          PluginSourceRelease,
	}
}

func wantSources(t *testing.T, cfg Config, source Source, keys ...string) {
	t.Helper()
	for _, key := range keys {
		wantEqual(t, "Source("+key+")", cfg.Source(key), source)
	}
}

func TestConfigLoadsWithoutCodexLogin(t *testing.T) {
	home := t.TempDir()
	loaded := loadBody(t, home, `{"version":2,"codex":{"homes":[{"id":2,"home":"`+filepath.Join(home, "codex")+`"}]}}`)
	if len(loaded.CodexAccounts) != 1 || loaded.CodexAccounts[0].ID != 2 {
		t.Fatalf("Codex accounts = %#v, want id 2", loaded.CodexAccounts)
	}
}

func TestResolvePathUsesOverrideAndCloneMarker(t *testing.T) {
	home := t.TempDir()
	override := filepath.Join(t.TempDir(), "custom.json")
	t.Setenv("PFM_CONFIG", override)
	got, err := ResolvePath(home)
	must(t, err)
	wantEqual(t, "override path", got, override)
	t.Setenv("PFM_CONFIG", "relative.json")
	if _, err := ResolvePath(home); err == nil || !strings.Contains(err.Error(), "PFM_CONFIG") {
		t.Fatalf("relative override error = %v, want PFM_CONFIG", err)
	}
	t.Setenv("PFM_CONFIG", "")
	repo := t.TempDir()
	must(t, paths.WriteSourceRepoMarker(home, repo))
	got, err = ResolvePath(home)
	must(t, err)
	wantEqual(t, "clone path", got, filepath.Join(repo, FileName))
}

func TestLoadWithoutMarkerIgnoresLegacyConfigAndHasNoWriterPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv(paths.EnvConfig, "")
	writeFile(t, filepath.Join(home, ".config", "pfm", FileName), `{"version":2,"theme":"tokyo-night"}`)
	loaded, err := Load("", home, nil)
	if err != nil || loaded.Path != "" || loaded.Exists || loaded.Theme == "tokyo-night" {
		t.Fatalf("legacy-only Load = path %q exists %t theme %q error %v",
			loaded.Path, loaded.Exists, loaded.Theme, err)
	}
	err = WriteDefault("", home, nil, false)
	if err == nil || !strings.Contains(err.Error(), "no source repo recorded") {
		t.Fatalf("WriteDefault without marker = %v", err)
	}
}

func TestUnusableMarkerIsALoadError(t *testing.T) {
	home := t.TempDir()
	t.Setenv(paths.EnvConfig, "")
	vanishedClone(t, home)
	loaded, err := Load("", home, nil)
	wantEqual(t, "Load error", strings.ReplaceAll(fmt.Sprint(err), home, "{home}"), vanishedCloneError)
	if loaded.Path != "" || loaded.Exists || !errors.Is(err, paths.ErrSourceRepoUnusable) {
		t.Fatalf("unusable marker Load = path %q exists %t error %v", loaded.Path, loaded.Exists, err)
	}
	written := fmt.Sprint(WriteDefault("", home, nil, false))
	wantEqual(t, "writer error", strings.ReplaceAll(written, home, "{home}"), vanishedCloneError)
}

func TestDefaultsWithDiscoveryRoots(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	got := Defaults(home, []string{
		filepath.Join(home, ".cc", "one", "projects"),
		filepath.Join(home, ".cc", "two", "projects"),
	})
	wantEqual(t, "Version", got.Version, Version)
	wantEqual(t, "Accounts", got.Accounts,
		[]Account{ccAccount(home, 1, "one", "🥇"), ccAccount(home, 2, "two", "🥈")})
	wantEqual(t, "Claude", got.Claude, defaultClaude(PermissionBypass, "claude"))
	wantEqual(t, "Codex", got.Codex, Codex{Yolo: true, Binary: "codex"})
	wantSources(t, got, SourceDefault, "version", "accounts", "claude.permissionMode", "claude.binary",
		"claude.cache1h", "codex.yolo", "codex.binary")
}

func TestDefaultEmojiOwnsTheConventionalBadgeRoster(t *testing.T) {
	for id, want := range map[int]string{1: "🥇", 2: "🥈", 3: "🥉", 4: "🍀", 99: "·"} {
		wantEqual(t, "DefaultEmoji("+strconv.Itoa(id)+")", DefaultEmoji(id), want)
	}
}

func TestDefaultsWithoutDiscoveryRootsDiscoversCredentialedAccountsAndNamesSkips(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	// 5 is torn mid-rewrite: the account stays, its token unknown.
	credentials := map[int]string{2: credentialsFixture, 3: credentialsFixture, 5: `{"claudeAiOauth":{"accessTo`}
	for _, account := range []int{1, 2, 3, 4, 5} {
		configDir := mkdir(t, filepath.Join(home, ".cc", strconv.Itoa(account)))
		if body, ok := credentials[account]; ok {
			writeFile(t, filepath.Join(configDir, ".credentials.json"), body)
		}
	}
	got := Defaults(home, nil)
	wantEqual(t, "Accounts", got.Accounts, []Account{
		ccAccount(home, 1, "1", "🥇"),
		ccAccount(home, 2, "2", "🥈"),
		ccAccount(home, 3, "3", "🥉"),
		ccAccount(home, 5, "5", DefaultEmoji(5)),
	})
	wantEqual(t, "AccountSkips", got.AccountSkips,
		[]AccountSkip{{ID: 4, ConfigDir: filepath.Join(home, ".cc", "4"), Reason: "no valid credentials"}})
}

func TestLoadAbsentReturnsDefaultsAndResolvedPath(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	path := filepath.Join(t.TempDir(), "nested", "machine.json")
	roots := []string{filepath.Join(home, ".cc", "1", "projects")}
	got, err := Load(path, home, roots)
	must(t, err)
	wantEqual(t, "Exists", got.Exists, false)
	wantEqual(t, "Path", got.Path, filepath.Clean(path))
	wantEqual(t, "Accounts", got.Accounts, Defaults(home, roots).Accounts)
}

func TestLoadConfiguredAccountsExpandHomeAndPreserveIDs(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	got := loadBody(t, home, `{
  "version": 1,
  "accounts": [
    {"id": 9, "configDir": "~/account-nine"},
    {"id": 2, "configDir": "$HOME/account-two"},
    {"id": 17, "configDir": "/srv/claude/account-seventeen"}
  ],
  "claude": {"permissionMode": "prompt", "binary": "claude-custom"},
  "codex": {"yolo": false, "binary": "codex-custom"}
}`)
	wantEqual(t, "Accounts", got.Accounts, []Account{
		{ID: 9, ConfigDir: filepath.Join(home, "account-nine"), Emoji: "·"},
		{ID: 2, ConfigDir: filepath.Join(home, "account-two"), Emoji: "🥈"},
		{ID: 17, ConfigDir: "/srv/claude/account-seventeen", Emoji: "·"},
	})
	wantEqual(t, "AccountIDs", got.AccountIDs(), []int{9, 2, 17})
	wantEqual(t, "Claude", got.Claude, defaultClaude(PermissionPrompt, "claude-custom"))
	wantEqual(t, "Codex", got.Codex, Codex{Yolo: false, Binary: "codex-custom"})
	wantEqual(t, "Exists", got.Exists, true)
	wantSources(t, got, SourceFile, "accounts", "claude.permissionMode",
		"claude.binary", "codex.yolo", "codex.binary", "version")
}

func TestLoadConfiguredAccountsDropUnregisteredDiscoverySkips(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	writeFile(t, filepath.Join(DefaultAccountDir(home, 1), ".credentials.json"),
		`{"claudeAiOauth":{"accessToken":"fixture"}}`)
	mkdir(t, DefaultAccountDir(home, 4))
	got := loadBody(t, home,
		fmt.Sprintf(`{"version":2,"accounts":[{"id":1,"configDir":%q}]}`, DefaultAccountDir(home, 1)))
	if len(got.AccountSkips) != 0 {
		t.Fatalf("configured roster leaked unregistered discovery skips: %#v", got.AccountSkips)
	}
}

func TestSkipsOutsideDirPreservesUnrelatedDiscoveryFailures(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	claudeRoot := filepath.Join(home, ".cc")
	codexFailure := AccountSkip{ConfigDir: filepath.Join(home, ".codex"), Reason: "codex discovery failed: fixture"}
	got := skipsOutsideDir([]AccountSkip{
		{ID: 4, ConfigDir: filepath.Join(claudeRoot, "4"), Reason: "no valid credentials"},
		codexFailure,
	}, claudeRoot)
	wantEqual(t, "skipsOutsideDir()", got, []AccountSkip{codexFailure})
}

func TestLoadUsesResolvePathWhenPathIsEmpty(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	repo := mkdir(t, filepath.Join(root, "clone"))
	must(t, paths.WriteSourceRepoMarker(home, repo))
	t.Setenv(paths.EnvConfig, "")
	path := writeFile(t, filepath.Join(repo, FileName), `{"version":2}`)
	got, err := Load("", home, nil)
	must(t, err)
	wantEqual(t, "Path", got.Path, path)
	wantEqual(t, "Exists", got.Exists, true)
}

func TestLoadRefusesAnUnusableConfig(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	dir := DefaultAccountDir(home, 2)
	for _, tc := range []struct{ name, json, want string }{
		{"duplicate account dir", fmt.Sprintf(`{"version":2,"accounts":[{"id":2,"configDir":%q},{"id":7,"configDir":%q}]}`, dir, dir+"/projects/.."), "config {path}: accounts: entry 2 configDir " + dir + " duplicates entry 1"},
		{"unsupported version", `{"version":99}`, "config {path}: version must be 1 or 2, got 99"},
		{"unknown top level", `{"version":1,"mystery":true}`, "parse config {path}: json: unknown field \"mystery\""},
		{"unknown claude key", `{"version":1,"claude":{"mystery":true}}`, "parse config {path}: json: unknown field \"mystery\""},
		{"unknown codex key", `{"version":1,"codex":{"mystery":true}}`, "parse config {path}: json: unknown field \"mystery\""},
		{"unknown account key", `{"version":1,"accounts":[{"id":1,"configDir":"/opt/fixture/cc","projectDir":"/opt/fixture/projects"}]}`, "parse config {path}: json: unknown field \"projectDir\""},
		{"unknown mcp key", `{"version":1,"mcp":{"mystery":true}}`, "parse config {path}: json: unknown field \"mystery\""},
		{"unknown ask engine", `{"version":1,"ask":{"bogus":{"model":"m"}}}`, "parse config {path}: ask.bogus: unknown engine \"bogus\" (want cc/claude, cx/codex, om/omp, ox/opencode)"},
		{"unknown ask engine prefs key", `{"version":1,"ask":{"claude":{"mystery":true}}}`, "parse config {path}: ask.claude: json: unknown field \"mystery\""},
		{"syntax", `{"version":1`, "parse config {path} at byte 12: unexpected EOF"},
		{"wrong type", `{"version":"one"}`, "parse config {path} at byte 16: json: cannot unmarshal string into Go struct field rawConfig.version of type int"},
		{"non-positive account id", `{"version":1,"accounts":[{"id":0,"configDir":"/tmp/cc"}]}`, "config {path}: accounts: entry 1 id must be positive"},
		{"duplicate account id", `{"version":1,"accounts":[{"id":2,"configDir":"/tmp/a"},{"id":2,"configDir":"/tmp/b"}]}`, "config {path}: accounts: duplicate id 2"},
		{"relative account path", `{"version":1,"accounts":[{"id":1,"configDir":"relative"}]}`, "config {path}: accounts: entry 1 configDir: must be absolute or start with ~/ or $HOME/, got \"relative\""},
		{"nul account path", "{\"version\":1,\"accounts\":[{\"id\":1,\"configDir\":\"/tmp/a\\u0000b\"}]}", "config {path}: accounts: entry 1 configDir: must not contain NUL"},
		{"state db number", `{"version":2,"state":{"db":12}}`, "parse config {path} at byte 29: json: cannot unmarshal number into Go struct field rawConfig.state.db of type string"},
		{"state db empty", `{"version":2,"state":{"db":""}}`, "config {path}: state.db must be non-empty"},
		{"state db relative", `{"version":2,"state":{"db":"relative.db"}}`, "config {path}: state.db: must be absolute or start with ~/ or $HOME/, got \"relative.db\""},
		{"installPing string", `{"version":2,"installPing":"no"}`, "config {path}: installPing must be true or false, got \"no\""},
		{"installPing number", `{"version":2,"installPing":0}`, "config {path}: installPing must be true or false, got 0"},
		{"installPing null", `{"version":2,"installPing":null}`, "config {path}: installPing must be true or false, got null"},
		{"remoteControl string", `{"version":2,"claude":{"remoteControl":"on"}}`, "parse config {path} at byte 43: json: cannot unmarshal string into Go struct field rawConfig.claude.remoteControl of type bool"},
		{"account remoteControl number", `{"version":2,"accounts":[{"id":1,"configDir":"~/one","claude":{"remoteControl":1}}]}`, "parse config {path} at byte 80: json: cannot unmarshal number into Go struct field rawConfig.accounts.0.claude.remoteControl of type bool"},
		{"empty theme", `{"version": 2, "claude": {"theme": ""}}`, "config {path}: claude.theme must be a non-empty string"},
		{"blank theme", `{"version": 2, "claude": {"theme": "   "}}`, "config {path}: claude.theme must be a non-empty string"},
		{"blank account theme", `{"version": 2, "accounts": [{"id": 3, "configDir": "~/three", "claude": {"theme": "  "}}]}`, "config {path}: accounts[0].theme must be a non-empty string"},
		{"unknown herdrTabStatus", `{"version":2,"chat":{"herdrTabStatus":"invalid"}}`, "config {path}: chat.herdrTabStatus must be emoji, text or off"},
		{"memoryLimitGB zero", `{"version":2,"chat":{"memoryLimitGB":0}}`, "config {path}: chat.memoryLimitGB must be a whole number of GB from 1 to 1000000, or null for no limit"},
		{"memoryLimitGB negative", `{"version":2,"chat":{"memoryLimitGB":-1}}`, "config {path}: chat.memoryLimitGB must be a whole number of GB from 1 to 1000000, or null for no limit"},
		{"memoryLimitGB past the largest", `{"version":2,"chat":{"memoryLimitGB":1000001}}`, "config {path}: chat.memoryLimitGB must be a whole number of GB from 1 to 1000000, or null for no limit"},
		{"memoryLimitGB a fraction", `{"version":2,"chat":{"memoryLimitGB":1.5}}`, "parse config {path} at byte 40: json: cannot unmarshal number 1.5 into Go struct field rawConfig.chat.memoryLimitGB of type int"},
		{"memoryLimitGB a string", `{"version":2,"chat":{"memoryLimitGB":"12"}}`, "parse config {path} at byte 41: json: cannot unmarshal string into Go struct field rawConfig.chat.memoryLimitGB of type int"},
		{"unknown systemPrompt", `{"version":1,"claude":{"systemPrompt":"vibes"}}`, "config {path}: claude.systemPrompt must be \"production\", \"lean\" or \"professor\", got \"vibes\""},
		{"log: {level: chatty}", `{"version": 2, "log": {"level": "chatty"}}`, "config {path}: log.level must be one of debug, info, warn, warning, error, off, got \"chatty\""},
		{"log: {components: {mcp: loud}}", `{"version": 2, "log": {"components": {"mcp": "loud"}}}`, "config {path}: log.components.mcp must be one of debug, info, warn, warning, error, off, got \"loud\""},
		{"log: {keepDays: -1}", `{"version": 2, "log": {"keepDays": -1}}`, "config {path}: log.keepDays must be 0..3650 (retired, no effect), got -1"},
		{"log: {keepDays: 4000}", `{"version": 2, "log": {"keepDays": 4000}}`, "config {path}: log.keepDays must be 0..3650 (retired, no effect), got 4000"},
		{"log: {keepFiles: 0}", `{"version": 2, "log": {"keepFiles": 0}}`, "config {path}: log.keepFiles must be 1..64 (segments kept whole per pfm home), got 0"},
		{"log: {keepFiles: 65}", `{"version": 2, "log": {"keepFiles": 65}}`, "config {path}: log.keepFiles must be 1..64 (segments kept whole per pfm home), got 65"},
		{"log: {maxMB: 0}", `{"version": 2, "log": {"maxMB": 0}}`, "config {path}: log.maxMB must be 1..1024 (megabytes per segment), got 0"},
		{"log: {maxMB: 4096}", `{"version": 2, "log": {"maxMB": 4096}}`, "config {path}: log.maxMB must be 1..1024 (megabytes per segment), got 4096"},
		{"log: {keep_files: 2}", `{"version": 2, "log": {"keep_files": 2}}`, "parse config {path}: json: unknown field \"keep_files\""},
		{"nameSync: {interval: 30s}", `{"version": 2, "nameSync": {"interval": "30s"}}`, "config {path}: nameSync.interval must be at least 1m0s, got 30s"},
		{"nameSync: {interval: 0s}", `{"version": 2, "nameSync": {"interval": "0s"}}`, "config {path}: nameSync.interval must be at least 1m0s, got 0s"},
		{"nameSync: {interval: -5m}", `{"version": 2, "nameSync": {"interval": "-5m"}}`, "config {path}: nameSync.interval must be at least 1m0s, got -5m0s"},
		{"nameSync: {interval: 15}", `{"version": 2, "nameSync": {"interval": "15"}}`, "config {path}: nameSync.interval must be a Go duration such as \"15m0s\", got \"15\""},
		{"nameSync: {interval: quarter hour}", `{"version": 2, "nameSync": {"interval": "quarter hour"}}`, "config {path}: nameSync.interval must be a Go duration such as \"15m0s\", got \"quarter hour\""},
		{"herdr keys not an object", `{"version":2,"herdr":{"keys":"prefix+a"}}`, "config {path}: herdr.keys must be an object of Herdr actions"},
		{"herdr keys an array", `{"version":2,"herdr":{"keys":[]}}`, "config {path}: herdr.keys must be an object of Herdr actions"},
		{"herdr action a number", `{"version":2,"herdr":{"keys":{"close_pane":1}}}`, "config {path}: herdr.keys.close_pane must be a key, an array of keys or null"},
		{"herdr action an object", `{"version":2,"herdr":{"keys":{"close_pane":{"key":"x"}}}}`, "config {path}: herdr.keys.close_pane must be a key, an array of keys or null"},
		{"herdr action list item a number", `{"version":2,"herdr":{"keys":{"next_workspace":["prefix+m",2]}}}`, "config {path}: herdr.keys.next_workspace[1] must be a string"},
		{"herdr action list item null", `{"version":2,"herdr":{"keys":{"next_workspace":[null]}}}`, "config {path}: herdr.keys.next_workspace[0] must be a string"},
		{"herdr action blank", `{"version":2,"herdr":{"keys":{"close_pane":" "}}}`, "config {path}: herdr.keys.close_pane must not be blank: null removes the binding"},
		{"herdr action list item empty", `{"version":2,"herdr":{"keys":{"next_workspace":["prefix+m",""]}}}`, "config {path}: herdr.keys.next_workspace[1] must not be blank"},
		{"herdr command key empty", `{"version":2,"herdr":{"keys":{"command":[{"key":"","type":"shell","command":"x"}]}}}`, "config {path}: herdr.keys.command[0].key must not be blank"},
		{"herdr command command blank", `{"version":2,"herdr":{"keys":{"command":[{"key":"a","type":"shell","command":"  "}]}}}`, "config {path}: herdr.keys.command[0].command must not be blank"},
		{"herdr command an object", `{"version":2,"herdr":{"keys":{"command":{"key":"x"}}}}`, "config {path}: herdr.keys.command must be an array of command tables"},
		{"herdr command null", `{"version":2,"herdr":{"keys":{"command":null}}}`, "config {path}: herdr.keys.command must be an array of command tables"},
		{"herdr command entry a string", `{"version":2,"herdr":{"keys":{"command":["prefix+a"]}}}`, "config {path}: herdr.keys.command[0] must be an object"},
		{"herdr command entry missing type", `{"version":2,"herdr":{"keys":{"command":[{"key":"a","type":"shell","command":"x"},{"key":"b","type":"shell","command":"y"},{"key":"c","command":"z"}]}}}`, "config {path}: herdr.keys.command[2].type is required (an entry holding only key removes pfm's command of that key)"},
		{"herdr command entry missing command", `{"version":2,"herdr":{"keys":{"command":[{"key":"a","type":"shell"}]}}}`, "config {path}: herdr.keys.command[0].command is required (an entry holding only key removes pfm's command of that key)"},
		{"herdr command entry missing key", `{"version":2,"herdr":{"keys":{"command":[{"type":"shell","command":"x"}]}}}`, "config {path}: herdr.keys.command[0].key is required"},
		{"herdr command entry unknown field", `{"version":2,"herdr":{"keys":{"command":[{"key":"a","type":"shell","command":"x","env":"y"}]}}}`, "config {path}: herdr.keys.command[0].env is not a command field: use key, type, description or command"},
		{"herdr command entry type a number", `{"version":2,"herdr":{"keys":{"command":[{"key":"a","type":1,"command":"x"}]}}}`, "config {path}: herdr.keys.command[0].type must be a string"},
		{"herdr command key repeated", `{"version":2,"herdr":{"keys":{"command":[{"key":"a","type":"shell","command":"x"},{"key":"a"}]}}}`, "config {path}: herdr.keys.command[1].key \"a\" repeats herdr.keys.command[0]"},
		{"unknown herdr key", `{"version":2,"herdr":{"mystery":1}}`, "parse config {path}: json: unknown field \"mystery\""},
		{"herdr keys at account scope", `{"version":2,"accounts":[{"id":1,"configDir":"~/one","herdr":{"keys":{}}}]}`, "parse config {path}: json: unknown field \"herdr\""},
	} {
		path := writeConfig(t, tc.json)
		_, err := Load(path, home, nil)
		if got := strings.ReplaceAll(errText(err), path, "{path}"); got != tc.want {
			t.Errorf("%s: Load error = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestMarshalKeepsWhatLoadRead compares the named top-level keys of the re-marshalled config.
func TestMarshalKeepsWhatLoadRead(t *testing.T) {
	for _, tc := range []struct{ name, json, keys, want string }{
		{"retired herdrTabPriority dropped", `{"version":2,"chat":{"herdrTabPriority":true}}`, "chat", "{\"chat\":null}"},
		{"herdrTabStatus emoji", `{"version":2,"chat":{"herdrTabStatus":"emoji"}}`, "chat", "{\"chat\":{\"herdrTabStatus\":\"emoji\"}}"},
		{"herdrTabStatus text", `{"version":2,"chat":{"herdrTabStatus":"text"}}`, "chat", "{\"chat\":{\"herdrTabStatus\":\"text\"}}"},
		{"herdrTabStatus off", `{"version":2,"chat":{"herdrTabStatus":"off"}}`, "chat", "{\"chat\":{\"herdrTabStatus\":\"off\"}}"},
		{"memoryLimitGB smallest", `{"version":2,"chat":{"memoryLimitGB":1}}`, "chat", "{\"chat\":{\"memoryLimitGB\":1}}"},
		{"memoryLimitGB largest", `{"version":2,"chat":{"memoryLimitGB":1000000}}`, "chat", "{\"chat\":{\"memoryLimitGB\":1000000}}"},
		{"memoryLimitGB null is unset", `{"version":2,"chat":{"memoryLimitGB":null}}`, "chat", "{\"chat\":null}"},
		{"nameSync interval", `{"version": 2, "nameSync": {"interval": "5m"}}`, "nameSync", "{\"nameSync\":{\"interval\":\"5m0s\"}}"},
		{"tmux titles", `{"version": 2, "tmux": {"titles": {"enabled": false}}}`, "tmux", "{\"tmux\":{\"titles\":{\"enabled\":false}}}"},
		{
			"herdr keys",
			`{"version":2,"herdr":{"keys":{"previous_workspace":"cmd+shift+up","next_workspace":["cmd+shift+down","prefix+m"],"toggle_sidebar":null,"command":[{"key":"prefix+a"},{"key":"cmd+\\","type":"shell","description":"","command":"pfm"}]}}}`,
			"herdr",
			`{"herdr":{"keys":{"command":[{"key":"prefix+a"},{"command":"pfm","key":"cmd+\\","type":"shell"}],"next_workspace":["cmd+shift+down","prefix+m"],"previous_workspace":"cmd+shift+up","toggle_sidebar":null}}}`,
		},
		{"herdr keys null is unset", `{"version":2,"herdr":{"keys":null}}`, "herdr", `{"herdr":null}`},
		{
			"claude theme top and per account",
			`{"version": 2, "accounts": [{"id": 3, "configDir": "~/three", "claude": {"theme": "light"}}], "claude": {"theme": "dark"}}`,
			"claude.theme accounts.0.claude.theme", "{\"accounts.0.claude.theme\":\"light\",\"claude.theme\":\"dark\"}",
		},
	} {
		body, err := Marshal(loadBody(t, t.TempDir(), tc.json), false)
		must(t, err)
		var all any
		must(t, json.Unmarshal(body, &all))
		picked := map[string]any{}
		for _, key := range strings.Fields(tc.keys) {
			node := all
			for _, part := range strings.Split(key, ".") {
				switch typed := node.(type) {
				case map[string]any:
					node = typed[part]
				case []any:
					index, err := strconv.Atoi(part)
					if err != nil || index >= len(typed) {
						t.Fatalf("%s: no %s in %s", tc.name, key, body)
					}
					node = typed[index]
				}
			}
			picked[key] = node
		}
		got, err := json.Marshal(picked)
		must(t, err)
		if string(got) != tc.want {
			t.Errorf("%s: marshalled = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestLoadAcceptsRetiredKeysWithoutChangingOtherPreferences(t *testing.T) {
	home := t.TempDir()
	account := filepath.Join(home, "account")
	body := func(claudeExtra, themeExtra, topExtra string) string {
		return `{"version":2,"claude":{"permissionMode":"prompt","cache1h":false` + claudeExtra + `},` +
			`"accounts":[{"id":1,"configDir":"` + account +
			`","claude":{"theme":"ocean"` + themeExtra + `}}]` + topExtra + `}`
	}
	want := loadBody(t, home, body("", "", ""))
	check := func(name, retired, absent string) {
		got := loadBody(t, home, retired)
		if !reflect.DeepEqual(got.Claude, want.Claude) || !reflect.DeepEqual(got.Accounts, want.Accounts) ||
			!reflect.DeepEqual(got.Sources, want.Sources) {
			t.Fatalf("retired %s changed effective preferences or sources", name)
		}
		if absent == "" {
			return
		}
		encoded, err := Marshal(got, false)
		must(t, err)
		if strings.Contains(string(encoded), absent) {
			t.Fatalf("serializer wrote retired key %s: %s", absent, encoded)
		}
	}
	for _, key := range []string{"compactNudge", "subagentStatuslineTrace"} {
		for _, value := range []string{`{"enabled":false,"start":0,"step":101}`, `false`, `true`, `null`, `[1,"old"]`} {
			extra := `,"` + key + `":` + value
			check(key+" value "+value, body(extra, extra, ""), key)
		}
	}
	// The previous release wrote a top-level extensions block whenever one was enabled.
	for _, value := range []string{`{"ponytail":{"enabled":true,"engines":["claude"]}}`, `{}`, `null`} {
		check("extensions value "+value, body("", "", `,"extensions":`+value), "")
	}
}

func TestV2ConfigDefaultsAndPerAccountOverrides(t *testing.T) {
	got := loadBody(t, filepath.Join(t.TempDir(), "home"), `{
  "version": 2,
  "theme": "tokyo-night",
  "accounts": [
    {"id": 1, "configDir": "~/one", "emoji": "A", "claude": {"permissionMode": "prompted"}, "codex": {"yolo": false}},
    {"id": 2, "configDir": "~/two", "emoji": "B"}
  ],
  "claude": {"permissionMode": "bypass", "binary": "claude-x"},
  "codex": {"yolo": true, "binary": "codex-x"},
  "ask": {"engine": "claude", "codex": {"model": "codex-model", "effort": "high"}, "claude": {"model": "claude-model", "effort": "low"}}
}`)
	wantEqual(t, "theme", got.Theme, "tokyo-night")
	wantEqual(t, "ask engine", got.Ask.Engine, pfmengine.Claude)
	wantEqual(t, "claude 1", got.EffectiveClaude(1).PermissionMode, "prompted")
	wantEqual(t, "claude 2", got.EffectiveClaude(2).PermissionMode, "bypass")
	wantEqual(t, "codex 1 yolo", got.EffectiveCodex(1).Yolo, false)
	wantEqual(t, "codex 2 yolo", got.EffectiveCodex(2).Yolo, true)
	wantEqual(t, "emojis", []string{got.EmojiFor(1), got.EmojiFor(2), got.EmojiFor(999)}, []string{"A", "B", "·"})
}

func TestV1ConfigStillLoadsWithV2Defaults(t *testing.T) {
	got := loadBody(t, filepath.Join(t.TempDir(), "home"),
		`{"version":1,"accounts":[{"id":4,"configDir":"~/four"}]}`)
	wantEqual(t, "version", got.Version, Version)
	wantEqual(t, "theme", got.Theme, "default")
	wantEqual(t, "ask engine", got.Ask.Engine, pfmengine.Codex)
	wantEqual(t, "account 4 emoji", got.EmojiFor(4), "🍀")
}

// A missing version reads as the current one (source default, so doctor shows it).
func TestLoadVersionMissingReadsCurrent(t *testing.T) {
	got := loadBody(t, t.TempDir(), `{"theme":"tokyo-night"}`)
	wantEqual(t, "InputVersion", got.InputVersion, Version)
	wantEqual(t, "version source", got.Source(keyVersion), SourceDefault)
	wantEqual(t, "theme", got.Theme, "tokyo-night")
}

func TestLoadCache1H(t *testing.T) {
	for _, tc := range []struct {
		name, json, key string
		source          Source
		top             bool
		account         int
		effective       bool
	}{
		{
			"absent everywhere defaults true", `{"version":2,"accounts":[{"id":1,"configDir":"~/one"}]}`,
			"claude.cache1h", SourceDefault, true, 1, true,
		},
		{
			"explicit false is honored", `{"version":2,"claude":{"cache1h":false}}`,
			"claude.cache1h", SourceFile, false, 1, false,
		},
		{
			"account overrides the top level",
			`{"version":2,"accounts":[{"id":3,"configDir":"~/three","claude":{"cache1h":false}}],"claude":{"cache1h":true}}`,
			"accounts[0].claude.cache1h", SourceFile, true, 3, false,
		},
		// The false-zero trap: a claude block setting only binary must not read cache1h as false.
		{
			"account block without it inherits",
			`{"version":2,"accounts":[{"id":5,"configDir":"~/five","claude":{"binary":"claude-five"}}],"claude":{"cache1h":true}}`,
			"accounts[0].claude.cache1h", SourceDefault, true, 5, true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := loadBody(t, filepath.Join(t.TempDir(), "home"), tc.json)
			wantEqual(t, "Claude.Cache1H", got.Claude.Cache1H, tc.top)
			wantEqual(t, "effective cache1h", got.EffectiveClaude(tc.account).Cache1H, tc.effective)
			wantSources(t, got, tc.source, tc.key)
		})
	}
}

func TestConfigInitJSONRoundTripsAndRedactsSecrets(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	path := filepath.Join(t.TempDir(), "config.json")
	content, err := MarshalDefault(home, nil)
	must(t, err)
	if strings.Contains(string(content), "//") {
		t.Fatalf("default config contains comments: %s", content)
	}
	if !strings.Contains(string(content), "\"level\": \"info\"") {
		t.Fatalf("default config carries no log.level default: %s", content)
	}
	// MarshalDefault itself installs nothing.
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat before install = %v", err)
	}
	loadBody(t, home, string(content))
	secret := []byte(`{"version":2,"mcp":{"authToken":"neutral-secret"}}`)
	if !strings.Contains(string(RedactSecrets(secret)), "<redacted>") {
		t.Fatal("RedactSecrets did not redact a secret-looking field")
	}
}

func TestDefaultsKeepPrimaryAccountWithoutCredentials(t *testing.T) {
	for _, roots := range []string{"empty", "default"} {
		for _, configured := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/configured=%t", roots, configured), func(t *testing.T) {
				home := filepath.Join(t.TempDir(), "home")
				var projects []string
				if roots == "default" {
					projects = []string{filepath.Join(home, ".claude", "projects")}
				}
				path := filepath.Join(t.TempDir(), "config.json")
				if configured {
					writeFile(t, path, `{"version":2}`)
				}
				got, err := Load(path, home, projects)
				must(t, err)
				wantEqual(t, "accounts", got.Accounts,
					[]Account{{ID: 1, ConfigDir: DefaultAccountDir(home, 1), Emoji: DefaultEmoji(1)}})
				wantEqual(t, "skips", len(got.AccountSkips), 0)
			})
		}
	}
}

func TestDefaultsDiscoversSeatsWithDefaultRoots(t *testing.T) {
	home := t.TempDir()
	for _, id := range []int{1, 2, 3} {
		mkdir(t, DefaultAccountDir(home, id))
	}
	writeFile(t, filepath.Join(DefaultAccountDir(home, 2), ".credentials.json"),
		`{"claudeAiOauth":{"accessToken":"fixture"}}`)
	for _, roots := range [][]string{nil, {filepath.Join(home, ".claude", "projects")}} {
		got := Defaults(home, roots)
		wantEqual(t, fmt.Sprintf("roots=%v accounts", roots), got.Accounts, []Account{
			{ID: 1, ConfigDir: DefaultAccountDir(home, 1), Emoji: DefaultEmoji(1)},
			{ID: 2, ConfigDir: DefaultAccountDir(home, 2), Emoji: DefaultEmoji(2)},
		})
		wantEqual(t, fmt.Sprintf("roots=%v skips", roots), got.AccountSkips,
			[]AccountSkip{{ID: 3, ConfigDir: DefaultAccountDir(home, 3), Reason: "no valid credentials"}})
	}
}

func TestLoadThirdParty(t *testing.T) {
	for _, tc := range []struct {
		name, mcp, wantError string
		want                 map[string]json.RawMessage
		file                 bool
	}{
		{"absent", `{}`, "", nil, false},
		{"empty", `{"thirdParty":{}}`, "", map[string]json.RawMessage{}, true},
		{"beside pfm's retired chat server", `{"servers":{"chat":{"enabled":true},"other":7},"http":{"port":0},"thirdParty":{"x":{}}}`, "", map[string]json.RawMessage{"x": json.RawMessage(`{}`)}, true},
		{"entries", `{"thirdParty":{"browser":{"type":"stdio","command":"x","args":["--flag"],"env":{"EXAMPLE":"value"},"custom":{"future":true}},"remote":{"type":"http","url":"https://example.invalid/mcp","headers":{"Authorization":"invented-token"}}}}`, "", map[string]json.RawMessage{
			"browser": json.RawMessage(`{"type":"stdio","command":"x","args":["--flag"],"env":{"EXAMPLE":"value"},"custom":{"future":true}}`),
			"remote":  json.RawMessage(`{"type":"http","url":"https://example.invalid/mcp","headers":{"Authorization":"invented-token"}}`),
		}, true},
		{"string", `{"thirdParty":{"x":"y"}}`, "mcp.thirdParty.x must be a JSON object (a Claude mcpServers entry)", nil, false},
		{"null", `{"thirdParty":{"x":null}}`, "mcp.thirdParty.x must be a JSON object (a Claude mcpServers entry)", nil, false},
		{"array", `{"thirdParty":{"x":[]}}`, "mcp.thirdParty.x must be a JSON object (a Claude mcpServers entry)", nil, false},
		{"number", `{"thirdParty":{"x":1}}`, "mcp.thirdParty.x must be a JSON object (a Claude mcpServers entry)", nil, false},
		{"boolean", `{"thirdParty":{"x":false}}`, "mcp.thirdParty.x must be a JSON object (a Claude mcpServers entry)", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			path := writeFile(t, filepath.Join(home, FileName), `{"version":2,"mcp":`+tc.mcp+`}`)
			got, err := Load(path, home, nil)
			if tc.wantError != "" {
				wantEqual(t, "Load error", errText(err), "config "+path+": "+tc.wantError)
				return
			}
			must(t, err)
			wantEqual(t, "thirdParty", got.MCP.ThirdParty, tc.want)
			wantSource := SourceDefault
			if tc.file {
				wantSource = SourceFile
			}
			wantEqual(t, "source", got.Source("mcp.thirdParty"), wantSource)
			// What pfm writes back holds the third-party entries alone.
			encoded, err := Marshal(got, false)
			must(t, err)
			var written struct {
				MCP map[string]map[string]json.RawMessage `json:"mcp"`
			}
			must(t, json.Unmarshal(encoded, &written))
			var wantMCP map[string]map[string]json.RawMessage
			if len(tc.want) > 0 {
				wantMCP = map[string]map[string]json.RawMessage{"thirdParty": tc.want}
			}
			wantEqual(t, "marshaled mcp keys", slices.Sorted(maps.Keys(written.MCP)), slices.Sorted(maps.Keys(wantMCP)))
			wantEqual(t, "marshaled entries", len(written.MCP["thirdParty"]), len(tc.want))
		})
	}
}

func TestMarshalThirdParty(t *testing.T) {
	home := t.TempDir()
	machine := Defaults(home, nil)
	machine.MCP.ThirdParty = map[string]json.RawMessage{
		"browser": json.RawMessage(
			`{"type":"stdio","command":"x","args":["--flag"],"env":{"API_TOKEN":"invented-secret","PLAIN":"value"},"custom":{"future":true}}`,
		),
		"remote": json.RawMessage(
			`{"type":"http","url":"https://example.invalid/mcp","headers":{"X-Example":"value"}}`,
		),
	}
	for _, redact := range []bool{false, true} {
		t.Run(strconv.FormatBool(redact), func(t *testing.T) {
			content, err := Marshal(machine, redact)
			must(t, err)
			loaded := loadBody(t, home, string(content))
			if len(loaded.MCP.ThirdParty) != len(machine.MCP.ThirdParty) {
				t.Fatalf("round trip entries = %s", loaded.MCP.ThirdParty)
			}
			for name, raw := range machine.MCP.ThirdParty {
				var want, got any
				if redact {
					raw = RedactSecrets(raw)
				}
				must(t, json.Unmarshal(raw, &want))
				must(t, json.Unmarshal(loaded.MCP.ThirdParty[name], &got))
				wantEqual(t, "round trip "+name, got, want)
			}
		})
	}
}
