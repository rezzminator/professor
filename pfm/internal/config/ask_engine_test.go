package config

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadRejectsExplicitAskEngineWithEmptyRoster(t *testing.T) {
	for _, testCase := range []struct {
		engine string
		claude bool
		codex  bool
		want   string
		fix    string
	}{
		{engine: "codex", claude: true, want: `ask.engine "codex" has zero Codex accounts; authenticate the default Codex home, add codex.homes, or choose claude`, fix: "codex.homes"},
		{engine: "claude", codex: true, want: `ask.engine "claude" has zero Claude accounts`, fix: "accounts"},
		{engine: "opencode", claude: true, want: `ask.engine "opencode" has zero OpenCode accounts`, fix: "opencode.db"},
		{engine: "omp", claude: true, want: `ask.engine "omp" has zero omp accounts`, fix: ".omp"},
	} {
		t.Run(testCase.engine, func(t *testing.T) {
			home := t.TempDir()
			if testCase.codex {
				writeCodexAuthFixture(t, filepath.Join(home, ".codex"))
			}
			accounts := "[]"
			if testCase.claude {
				accounts = `[{"id":1,"configDir":"~/claude-one"}]`
			}
			path := writeConfig(
				t,
				fmt.Sprintf(`{"version":2,"accounts":%s,"ask":{"engine":%q}}`, accounts, testCase.engine),
			)
			_, err := Load(path, home, nil)
			if err == nil || !strings.Contains(err.Error(), testCase.want) ||
				!strings.Contains(err.Error(), testCase.fix) {
				t.Fatalf("Load() error=%v, want %q and fix %q", err, testCase.want, testCase.fix)
			}
			if testCase.engine == "codex" && err.Error() != "config "+path+": "+testCase.want {
				t.Fatalf("Load() error=%v, want %q", err, "config "+path+": "+testCase.want)
			}
		})
	}
}

func TestAskCodexDefaultHomeRecognizesLoginModes(t *testing.T) {
	for _, tc := range []struct{ name, auth, prefs string }{
		{"tokens", `{"tokens":{"access_token":"token","account_id":"account"}}`, ""},
		{"api key", `{"OPENAI_API_KEY":"fixture-key"}`, ""},
		{"keyring", "", `cli_auth_credentials_store = "keyring"`},
		{"auto", "", `cli_auth_credentials_store = "auto"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			codex := mkdir(t, filepath.Join(home, ".codex"))
			for name, content := range map[string]string{"auth.json": tc.auth, "config.toml": tc.prefs} {
				if content != "" {
					writeFile(t, filepath.Join(codex, name), content)
				}
			}
			path := writeFile(t, filepath.Join(home, FileName), `{"version":2,"accounts":[],"ask":{"engine":"codex"}}`)
			got, err := Load(path, home, nil, codex)
			if err != nil || len(got.CodexAccounts) != 1 || got.CodexAccounts[0].Home != codex {
				t.Fatalf("default roster: %#v error=%v", got.CodexAccounts, err)
			}
		})
	}
}
